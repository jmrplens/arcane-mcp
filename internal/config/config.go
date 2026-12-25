// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package config resolves the server configuration from, in increasing
// precedence, ~/.arcane-mcp.env, the file ARCANE_MCP_ENV_FILE (or
// --env-file) names, the environment and command-line flags. A .env in the
// working directory is never loaded (envfile.go).
package config

import (
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
)

// Surfaces.
const (
	SurfaceDynamic    = "dynamic"
	SurfaceMeta       = "meta"
	SurfaceIndividual = "individual"
)

// Defaults of the settings that have one.
const (
	DefaultEnvironmentID    = "0"
	DefaultMaxDownloadBytes = 4 << 20
	DefaultTimeout          = 60 * time.Second
	DefaultLogLevel         = "info"

	// DefaultElicitationTimeout is ARCANE_MCP_ELICITATION_TIMEOUT: how long
	// a destructive call waits for the user's answer to the confirmation
	// question before it is refused. Keep it equal to
	// toolutil.DefaultElicitTimeout.
	DefaultElicitationTimeout = 5 * time.Minute
	// DefaultActionTimeout is ARCANE_MCP_ACTION_TIMEOUT: the overall deadline
	// of one action, streamed progress and downloads included, above the
	// per-request ARCANE_MCP_TIMEOUT. Keep it equal to
	// toolutil.DefaultActionTimeout.
	DefaultActionTimeout = 30 * time.Minute

	// DefaultHTTPMaxAPIKeys is ARCANE_MCP_HTTP_MAX_API_KEYS: a team's worth
	// of distinct Arcane keys, each costing one MCP server with its
	// registered surface and Arcane client.
	DefaultHTTPMaxAPIKeys = 100
	// DefaultHTTPAPIKeyIdleTimeout is ARCANE_MCP_HTTP_API_KEY_IDLE_TIMEOUT.
	// A key's server is only reclaimed once it has no session left, so this
	// is how long an unused server is kept for a client that comes back; it
	// is cheap to rebuild.
	DefaultHTTPAPIKeyIdleTimeout = 10 * time.Minute
	// DefaultHTTPSessionIdleTimeout is ARCANE_MCP_HTTP_SESSION_IDLE_TIMEOUT:
	// a session no request has used for this long is closed. Every client
	// that is still there pings or calls well within it.
	DefaultHTTPSessionIdleTimeout = 30 * time.Minute
	// DefaultHTTPMaxSessions is ARCANE_MCP_HTTP_MAX_SESSIONS: live sessions
	// over every key, so that opening sessions in a loop cannot grow the
	// server without bound either.
	DefaultHTTPMaxSessions = 1000
	// DefaultHTTPMaxConcurrentRequests is
	// ARCANE_MCP_HTTP_MAX_CONCURRENT_REQUESTS: POST and DELETE requests
	// being served at once over every client, each of which may hold a
	// request to Arcane. Event streams (GET) are not counted; there is at
	// most one per session.
	DefaultHTTPMaxConcurrentRequests = 64
	// DefaultHTTPMaxBodyBytes is ARCANE_MCP_HTTP_MAX_BODY_BYTES: room for one
	// upload.chunk_put at Arcane's default 10 MiB chunk, base64-encoded
	// (13.4 MiB), with the JSON around it. The SDK's own default, 4 MiB,
	// refuses that chunk.
	DefaultHTTPMaxBodyBytes = 16 << 20
	// DefaultStdioMaxLineBytes is ARCANE_MCP_STDIO_MAX_LINE_BYTES: the
	// SDK's own stdio frame limit (mcp.DefaultMaxLineLength), equal to
	// DefaultHTTPMaxBodyBytes so both transports take the same upload chunk.
	DefaultStdioMaxLineBytes = 16 << 20
)

// Config is the resolved configuration.
type Config struct {
	ArcaneURL     string
	APIKey        string
	Username      string
	Password      string
	SkipTLSVerify bool
	EnvironmentID string

	Surface          string
	ReadOnly         bool
	SafeMode         bool
	Exclude          []string
	MaxDownloadBytes int64
	Timeout          time.Duration
	// StdioMaxLineBytes bounds one stdio line (one JSON-RPC message); a
	// longer one is answered with an error and the session goes on.
	StdioMaxLineBytes int

	// Elicitation asks the user to confirm a destructive call without
	// confirm through MCP elicitation, when the client supports it.
	Elicitation bool
	// ElicitationTimeout bounds the wait for the user's answer.
	ElicitationTimeout time.Duration
	// ActionTimeout bounds one action's execution.
	ActionTimeout time.Duration
	// AuditLog writes one info record per tool call.
	AuditLog bool
	// AuditLogArgNames adds the argument names (never values) to them.
	AuditLogArgNames bool

	// HTTPAddr enables the Streamable HTTP transport when set.
	HTTPAddr string
	// HTTPToken, when set, must be presented as a Bearer token by HTTP
	// clients.
	HTTPToken string
	// HTTPMaxAPIKeys bounds the MCP servers kept at once, one per distinct
	// Arcane API key.
	HTTPMaxAPIKeys int
	// HTTPAPIKeyIdleTimeout reclaims a key's server once it has had no
	// session and no request for this long (0: only when room is needed).
	HTTPAPIKeyIdleTimeout time.Duration
	// HTTPSessionIdleTimeout closes a session after this long without a
	// request (0: never).
	HTTPSessionIdleTimeout time.Duration
	// HTTPMaxSessions bounds the live sessions over every key.
	HTTPMaxSessions int
	// HTTPMaxConcurrentRequests bounds the POST and DELETE requests being
	// served at once.
	HTTPMaxConcurrentRequests int
	// HTTPMaxBodyBytes bounds an HTTP request body.
	HTTPMaxBodyBytes int64
	// HTTPTrustedOrigins may make cross-origin browser requests; "*"
	// accepts every origin.
	HTTPTrustedOrigins []string
	// HTTPAllowedHosts, when set, are the only Host values /mcp answers
	// (host names, or host:port); empty accepts any Host.
	HTTPAllowedHosts []string
	// HTTPStateless serves Streamable HTTP without sessions: each POST
	// stands alone (protocol 2026-07-28's transport).
	HTTPStateless bool
	// HTTPAuthConfig: the authentication mode, auth-failure budget and rate
	// limit of the HTTP transport.
	HTTPAuthConfig
	// InstanceConfig: the Arcane instances served (ARCANE_URL as a list).
	InstanceConfig
	// EndpointConfig: HTTP without ARCANE_URL, each client naming its own
	// Arcane (endpoint.go).
	EndpointConfig
	// ListenerConfig: TLS, unix socket and drain delay of the HTTP listener.
	ListenerConfig
	// DiscoveryConfig: the server card and its rate limit (discovery.go).
	DiscoveryConfig

	// DisableIcons sends no icons (ARCANE_MCP_ICONS=off; see the icons
	// block at the end of this file).
	DisableIcons bool
	// DisableOutputSchemas declares no output schema on any tool,
	// arcane_find_action's own included (ARCANE_MCP_OUTPUT_SCHEMAS=off; see
	// the block at the end of this file).
	DisableOutputSchemas bool

	// LogLevel is the level of the stderr log: ARCANE_MCP_LOG_LEVEL, or the
	// deprecated LOG_LEVEL.
	LogLevel string
	// Warnings are problems with the configuration that do not stop the
	// server (a deprecated variable in use); the caller logs them once its
	// logger exists.
	Warnings []string
}

// Variable documents one environment variable for --help.
type Variable struct {
	Name, Default, Usage string
}

// Variables lists every environment variable Load reads, in the order --help
// shows them.
var Variables = []Variable{
	{"ARCANE_URL", "", "Arcane server URL (required)"},
	{"ARCANE_API_KEY", "", "Arcane API key, sent as X-API-Key"},
	{"ARCANE_USERNAME", "", "Arcane username, for a logged-in session"},
	{"ARCANE_PASSWORD", "", "Arcane password, for a logged-in session"},
	{"ARCANE_ENVIRONMENT_ID", DefaultEnvironmentID, "default environment ID"},
	{"ARCANE_SKIP_TLS_VERIFY", "false", "skip TLS verification (on/off)"},
	{"ARCANE_MCP_TOOL_SURFACE", SurfaceDynamic, "dynamic, meta or individual"},
	{"ARCANE_MCP_READ_ONLY", "false", "expose only read-only actions (on/off)"},
	{"ARCANE_MCP_SAFE_MODE", "false", "preview mutating actions instead of running them (on/off)"},
	{"ARCANE_MCP_EXCLUDE_TOOLS", "", "comma-separated action IDs, domains or tool names to hide"},
	{"ARCANE_MCP_MAX_DOWNLOAD_BYTES", strconv.Itoa(DefaultMaxDownloadBytes), "cap for downloads and collected stream output (bytes)"},
	{"ARCANE_MCP_STDIO_MAX_LINE_BYTES", strconv.Itoa(DefaultStdioMaxLineBytes), "largest stdio message (bytes); a longer one is answered with an error and the session goes on"},
	{"ARCANE_MCP_TIMEOUT", DefaultTimeout.String(), "timeout of one non-streaming Arcane request"},
	{"ARCANE_MCP_ACTION_TIMEOUT", DefaultActionTimeout.String(), "overall deadline of one action, streams and downloads included (at least ARCANE_MCP_TIMEOUT; unset, the longer of the two); also bounds how long a stdio server whose stdin closed waits for the answers still owed"},
	{"ARCANE_MCP_ELICITATION", "true", "ask the user to confirm destructive actions through MCP elicitation when the client supports it (on/off)"},
	{"ARCANE_MCP_ELICITATION_TIMEOUT", DefaultElicitationTimeout.String(), "how long to wait for the user's answer before refusing"},
	{"ARCANE_MCP_AUDIT_LOG", "true", "one info log record per tool call (on/off)"},
	{"ARCANE_MCP_AUDIT_LOG_ARG_NAMES", "false", "add argument names, never values, to the audit records (on/off)"},
	{"ARCANE_MCP_HTTP_ADDR", "", "serve Streamable HTTP on this address instead of stdio"},
	{"ARCANE_MCP_HTTP_TOKEN", "", "bearer token every HTTP client must present (without it, HTTP is for trusted networks only)"},
	{"ARCANE_MCP_HTTP_MAX_API_KEYS", strconv.Itoa(DefaultHTTPMaxAPIKeys), "distinct Arcane API keys served at once"},
	{"ARCANE_MCP_HTTP_API_KEY_IDLE_TIMEOUT", DefaultHTTPAPIKeyIdleTimeout.String(), "reclaim a key's server this long after its last session ended (0: only when room is needed)"},
	{"ARCANE_MCP_HTTP_SESSION_IDLE_TIMEOUT", DefaultHTTPSessionIdleTimeout.String(), "close a session after this long without a request (0: never)"},
	{"ARCANE_MCP_HTTP_MAX_SESSIONS", strconv.Itoa(DefaultHTTPMaxSessions), "live HTTP sessions over every key"},
	{"ARCANE_MCP_HTTP_MAX_CONCURRENT_REQUESTS", strconv.Itoa(DefaultHTTPMaxConcurrentRequests), "HTTP POST and DELETE requests served at once"},
	{"ARCANE_MCP_HTTP_MAX_BODY_BYTES", strconv.Itoa(DefaultHTTPMaxBodyBytes), "largest HTTP request body (bytes)"},
	{"ARCANE_MCP_HTTP_TRUSTED_ORIGINS", "", "comma-separated browser origins allowed to call /mcp cross-origin (* for any)"},
	{"ARCANE_MCP_HTTP_ALLOWED_HOSTS", "", "comma-separated Host names (or host:port) /mcp answers, against DNS rebinding (empty: any)"},
	{"ARCANE_MCP_HTTP_STATELESS", "false", "stateless Streamable HTTP, protocol 2026-07-28's transport: no sessions, each POST stands alone, GET and DELETE answer 405 (on/off)"},
	{iconsVariable, "true", iconsUsage},
	{outputSchemasVariable, "true", outputSchemasUsage},
	{"ARCANE_MCP_LOG_LEVEL", DefaultLogLevel, "debug, info, warn or error"},
	{"LOG_LEVEL", "", "deprecated alias of ARCANE_MCP_LOG_LEVEL, read only when that is unset"},
	{EnvFileVar, "", "one dotenv file to load besides ~/" + EnvFileName + ", by absolute path; read from the environment only, never from a file (a .env in the working directory is never loaded)"},
}

// ErrHelp is returned by Load when the arguments ask for help (-h, --help);
// the caller prints Usage and exits successfully.
var ErrHelp = flag.ErrHelp

// Load reads the dotenv files LoadEnvFiles accepts, the environment and
// args.
func Load(args []string) (*Config, error) {
	c, _, err := LoadReport(args)
	return c, err
}

// LoadReport is Load that also returns what LoadEnvFiles did, whether or not
// the configuration then loads, so the caller can announce it (Announce)
// without loading the files a second time: the process loads them once.
// With help asked for, nothing is loaded and the report is empty.
func LoadReport(args []string) (*Config, EnvFileReport, error) {
	// Help wins over everything, a broken environment included: it is what
	// one asks for to fix it.
	if wantsHelp(args) {
		return nil, EnvFileReport{}, ErrHelp
	}
	report := LoadEnvFiles(args)
	c, err := load(args)
	return c, report, err
}

// load reads the environment, already filled from the dotenv files, and args.
func load(args []string) (*Config, error) {
	// The environment's errors wait for the flags: whether the HTTP-only
	// ones count depends on --http, and every problem is listed at once.
	c, envErrs := fromEnvironment()
	fs, lists := flagSet(c)
	fs.SetOutput(io.Discard)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil, ErrHelp
		}
		return nil, fmt.Errorf("config: %w", errors.Join(envErrs.of(c.HTTPAddr != ""), flagError(err)))
	}
	if fs.NArg() > 0 {
		return nil, fmt.Errorf("config: %w", errors.Join(envErrs.of(c.HTTPAddr != ""), unexpectedArgument(fs.Arg(0), len(args)-fs.NArg()+1)))
	}
	// An HTTP-only setting is read only for an HTTP server: on stdio a
	// value that cannot be read is ignored like any other (the warning
	// below names it).
	if err := envErrs.of(c.HTTPAddr != ""); err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	actionTimeoutSet := env("ARCANE_MCP_ACTION_TIMEOUT", "") != ""
	fs.Visit(func(f *flag.Flag) { actionTimeoutSet = actionTimeoutSet || f.Name == "action-timeout" })
	if !actionTimeoutSet && c.ActionTimeout < c.Timeout {
		// The default deadline never makes a configuration that started
		// before ARCANE_MCP_ACTION_TIMEOUT existed fail: it grows to the
		// per-request timeout. Only an explicit shorter value is refused.
		c.ActionTimeout = c.Timeout
	}
	c.Exclude = splitList(*lists.exclude)
	c.HTTPTrustedOrigins = splitList(*lists.origins)
	c.HTTPAllowedHosts = splitList(*lists.hosts)
	c.InstanceChoice = strings.TrimSpace(firstNonEmpty(c.InstanceChoice, env("ARCANE_MCP_INSTANCE", "")))
	c.resolveEndpoint(fs)
	if c.HTTPAddr == "" {
		if w := httpOnlyWarning(httpOnlyIgnored(fs)); w != "" {
			c.Warnings = append(c.Warnings, w)
		}
	}
	if verr := c.Validate(); verr != nil {
		return nil, verr
	}
	c.applyInstances()
	c.Warnings = append(c.Warnings, c.credentialWarnings()...)
	return c, nil
}

// fromEnvironment reads every variable. A value that cannot be read is an
// error rather than a silent fallback to the default: a mistyped
// ARCANE_MCP_READ_ONLY must not leave the server writing, and a mistyped
// limit must not leave it unbounded or at a value nobody chose. The errors of
// HTTP-only settings (IsHTTPOnly) come apart (envErrors): they stop an HTTP
// server only, since whether the server serves HTTP is known once the flags
// are read (--http), and a stdio server ignores those settings.
func fromEnvironment() (*Config, envErrors) {
	var errs []error
	sw := func(key string) bool {
		v, err := envSwitch(key, false)
		errs = append(errs, err)
		return v
	}
	// swOn reads a switch that is on when unset.
	swOn := func(key string) bool {
		v, err := envSwitch(key, true)
		errs = append(errs, err)
		return v
	}
	num := func(key string, def int64) int64 {
		v, err := envInt(key, def)
		errs = append(errs, err)
		return v
	}
	count := func(key string, def int) int {
		v, err := envCount(key, def)
		errs = append(errs, err)
		return v
	}
	dur := func(key string, def time.Duration) time.Duration {
		v, err := envDuration(key, def)
		errs = append(errs, err)
		return v
	}
	// stdioMaxLine reads ARCANE_MCP_STDIO_MAX_LINE_BYTES, which has no
	// "off": a stdio line is always bounded.
	stdioMaxLine := func() int {
		v := count("ARCANE_MCP_STDIO_MAX_LINE_BYTES", DefaultStdioMaxLineBytes)
		if v <= 0 {
			errs = append(errs, errors.New("ARCANE_MCP_STDIO_MAX_LINE_BYTES must be positive"))
		}
		return v
	}
	c := &Config{
		ArcaneURL:        env("ARCANE_URL", ""),
		APIKey:           env("ARCANE_API_KEY", ""),
		Username:         env("ARCANE_USERNAME", ""),
		Password:         env("ARCANE_PASSWORD", ""),
		SkipTLSVerify:    sw("ARCANE_SKIP_TLS_VERIFY"),
		EnvironmentID:    env("ARCANE_ENVIRONMENT_ID", DefaultEnvironmentID),
		Surface:          env("ARCANE_MCP_TOOL_SURFACE", SurfaceDynamic),
		ReadOnly:         sw("ARCANE_MCP_READ_ONLY"),
		SafeMode:         sw("ARCANE_MCP_SAFE_MODE"),
		Exclude:          splitList(env("ARCANE_MCP_EXCLUDE_TOOLS", "")),
		MaxDownloadBytes: num("ARCANE_MCP_MAX_DOWNLOAD_BYTES", DefaultMaxDownloadBytes),
		Timeout:          dur("ARCANE_MCP_TIMEOUT", DefaultTimeout),

		StdioMaxLineBytes: stdioMaxLine(),

		Elicitation:        swOn("ARCANE_MCP_ELICITATION"),
		ElicitationTimeout: dur("ARCANE_MCP_ELICITATION_TIMEOUT", DefaultElicitationTimeout),
		ActionTimeout:      dur("ARCANE_MCP_ACTION_TIMEOUT", DefaultActionTimeout),
		AuditLog:           swOn("ARCANE_MCP_AUDIT_LOG"),
		AuditLogArgNames:   sw("ARCANE_MCP_AUDIT_LOG_ARG_NAMES"),

		HTTPAddr:                  env("ARCANE_MCP_HTTP_ADDR", ""),
		HTTPToken:                 env("ARCANE_MCP_HTTP_TOKEN", ""),
		HTTPMaxAPIKeys:            count("ARCANE_MCP_HTTP_MAX_API_KEYS", DefaultHTTPMaxAPIKeys),
		HTTPAPIKeyIdleTimeout:     dur("ARCANE_MCP_HTTP_API_KEY_IDLE_TIMEOUT", DefaultHTTPAPIKeyIdleTimeout),
		HTTPSessionIdleTimeout:    dur("ARCANE_MCP_HTTP_SESSION_IDLE_TIMEOUT", DefaultHTTPSessionIdleTimeout),
		HTTPMaxSessions:           count("ARCANE_MCP_HTTP_MAX_SESSIONS", DefaultHTTPMaxSessions),
		HTTPMaxConcurrentRequests: count("ARCANE_MCP_HTTP_MAX_CONCURRENT_REQUESTS", DefaultHTTPMaxConcurrentRequests),
		HTTPMaxBodyBytes:          num("ARCANE_MCP_HTTP_MAX_BODY_BYTES", DefaultHTTPMaxBodyBytes),
		HTTPTrustedOrigins:        splitList(env("ARCANE_MCP_HTTP_TRUSTED_ORIGINS", "")),
		HTTPAllowedHosts:          splitList(env("ARCANE_MCP_HTTP_ALLOWED_HOSTS", "")),
		HTTPStateless:             sw("ARCANE_MCP_HTTP_STATELESS"),
		DisableIcons:              !swOn(iconsVariable),
		DisableOutputSchemas:      !swOn(outputSchemasVariable),
	}
	var authErr error
	c.HTTPAuthConfig, authErr = httpAuthFromEnvironment()
	errs = append(errs, authErr)
	var listenerErr error
	c.ListenerConfig, listenerErr = listenerFromEnvironment()
	errs = append(errs, listenerErr)
	var discoveryErr error
	c.DiscoveryConfig, discoveryErr = discoveryFromEnvironment()
	errs = append(errs, discoveryErr)
	var endpointErr error
	c.EndpointConfig, endpointErr = endpointFromEnvironment()
	errs = append(errs, endpointErr)
	c.LogLevel, c.Warnings = logLevelFromEnvironment()
	all := errors.Join(errs...)
	return c, envErrors{all: all, general: errors.Join(generalErrors(all)...)}
}

// unexpectedArgument is the error of an argument, the nth from 1, that is no
// flag and no flag's value. It is quoted only when it is the on or off value
// of a flag written apart from it (--read-only false): it may be a URL with a
// password, a key, or what follows a space in one that was not quoted.
func unexpectedArgument(arg string, n int) error {
	if _, ok := parseSwitch(arg); ok {
		return fmt.Errorf("unexpected argument %q (a flag that is on or off takes its value after =, as in --read-only=false)", arg)
	}
	return fmt.Errorf("unexpected argument %d (not quoted: it may be part of a password or a key. A value with a space needs quotes)", n)
}

// flagError is the flag package's error, without a value that may hold a
// secret and without the flag it names unless that could be the name of one:
// a word that starts with a dash after a space in an unquoted value is read
// as a flag.
func flagError(err error) error {
	for _, invalid := range []string{"invalid value ", "invalid boolean value "} {
		rest, _ := strings.CutPrefix(err.Error(), invalid)
		if value, qerr := strconv.QuotedPrefix(rest); qerr == nil {
			plain, _ := strconv.Unquote(value)
			return errors.New(invalid + quoted(plain) + rest[len(value):])
		}
	}
	const undefined, syntax = "flag provided but not defined: -", "bad flag syntax: "
	name, isUndefined := strings.CutPrefix(err.Error(), undefined)
	if (isUndefined && !flagName.MatchString(name)) || strings.HasPrefix(err.Error(), syntax) {
		return errors.New("an argument that starts with a dash is not a flag of this server (not quoted: it may be part of a password or a key. A value with a space needs quotes)")
	}
	return err
}

// flagName is how this server's flags are spelled.
var flagName = regexp.MustCompile(`^[a-z]+(?:-[a-z]+)*$`)

// logLevelFromEnvironment reads ARCANE_MCP_LOG_LEVEL, falling back to the
// deprecated LOG_LEVEL with a warning. LOG_LEVEL is a name other software in
// the same environment may use with its own values, so a value of it that is
// not a level is not an error, as ARCANE_MCP_LOG_LEVEL's is (see Validate):
// it is ignored, with a warning.
func logLevelFromEnvironment() (level string, warnings []string) {
	level = env("ARCANE_MCP_LOG_LEVEL", "")
	legacy := env("LOG_LEVEL", "")
	switch {
	case level != "" && legacy != "":
		warnings = append(warnings, "LOG_LEVEL is deprecated and ignored because ARCANE_MCP_LOG_LEVEL is set; remove LOG_LEVEL")
	case level != "":
	case legacy == "":
		level = DefaultLogLevel
	case validLogLevel(legacy):
		level = legacy
		warnings = append(warnings, "LOG_LEVEL is deprecated: rename it to ARCANE_MCP_LOG_LEVEL")
	default:
		level = DefaultLogLevel
		warnings = append(warnings, fmt.Sprintf("LOG_LEVEL=%s is not a log level and is ignored (LOG_LEVEL is deprecated: set ARCANE_MCP_LOG_LEVEL to debug, info, warn or error)", quoted(legacy)))
	}
	return level, warnings
}

// validLogLevel reports whether s names a log level (debug, info, warn or
// error, in any case, optionally with an offset such as warn+2).
func validLogLevel(s string) bool {
	var l slog.Level
	return l.UnmarshalText([]byte(s)) == nil
}

// listFlags are the comma-separated flags, which the caller splits after
// parsing.
type listFlags struct {
	exclude, origins, hosts *string
}

// wantsHelp reports whether args ask for help before any non-flag argument.
func wantsHelp(args []string) bool {
	for _, a := range args {
		switch a {
		case "-h", "-help", "--help", "--h":
			return true
		case "--":
			return false
		}
	}
	return false
}

// flagSet returns the command-line flags over c, plus the list flags. The
// token has no flag on purpose: a command line is visible to every user of
// the host.
func flagSet(c *Config) (fs *flag.FlagSet, lists listFlags) {
	fs = flag.NewFlagSet("arcane-mcp", flag.ContinueOnError)
	fs.StringVar(&c.ArcaneURL, "arcane-url", c.ArcaneURL, "Arcane server URL (ARCANE_URL)")
	fs.StringVar(&c.EnvironmentID, "environment", c.EnvironmentID, "default environment ID (ARCANE_ENVIRONMENT_ID)")
	fs.StringVar(&c.Surface, "tool-surface", c.Surface, "tool surface: dynamic, meta or individual (ARCANE_MCP_TOOL_SURFACE)")
	fs.BoolVar(&c.ReadOnly, "read-only", c.ReadOnly, "expose only read-only actions (ARCANE_MCP_READ_ONLY)")
	fs.BoolVar(&c.SafeMode, "safe-mode", c.SafeMode, "preview mutating actions instead of running them (ARCANE_MCP_SAFE_MODE)")
	fs.BoolVar(&c.Elicitation, "elicitation", c.Elicitation, "ask the user to confirm destructive actions through MCP elicitation when the client supports it (ARCANE_MCP_ELICITATION)")
	fs.DurationVar(&c.ElicitationTimeout, "elicitation-timeout", c.ElicitationTimeout, "how long to wait for the user's answer before refusing (ARCANE_MCP_ELICITATION_TIMEOUT)")
	fs.DurationVar(&c.ActionTimeout, "action-timeout", c.ActionTimeout, "overall deadline of one action, streams and downloads included (ARCANE_MCP_ACTION_TIMEOUT)")
	fs.BoolVar(&c.AuditLog, "audit-log", c.AuditLog, "one info log record per tool call (ARCANE_MCP_AUDIT_LOG)")
	fs.BoolVar(&c.AuditLogArgNames, "audit-log-arg-names", c.AuditLogArgNames, "add argument names, never values, to the audit records (ARCANE_MCP_AUDIT_LOG_ARG_NAMES)")
	fs.BoolVar(&c.SkipTLSVerify, "skip-tls-verify", c.SkipTLSVerify, "skip TLS verification (ARCANE_SKIP_TLS_VERIFY)")
	fs.StringVar(&c.HTTPAddr, "http", c.HTTPAddr, "serve Streamable HTTP on this address instead of stdio (ARCANE_MCP_HTTP_ADDR)")
	fs.IntVar(&c.HTTPMaxAPIKeys, "http-max-api-keys", c.HTTPMaxAPIKeys, "distinct Arcane API keys served at once (ARCANE_MCP_HTTP_MAX_API_KEYS)")
	fs.DurationVar(&c.HTTPAPIKeyIdleTimeout, "http-api-key-idle-timeout", c.HTTPAPIKeyIdleTimeout, "reclaim a key's server this long after its last session ended, 0 only when room is needed (ARCANE_MCP_HTTP_API_KEY_IDLE_TIMEOUT)")
	fs.DurationVar(&c.HTTPSessionIdleTimeout, "http-session-idle-timeout", c.HTTPSessionIdleTimeout, "close a session after this long without a request, 0 never (ARCANE_MCP_HTTP_SESSION_IDLE_TIMEOUT)")
	fs.IntVar(&c.HTTPMaxSessions, "http-max-sessions", c.HTTPMaxSessions, "live HTTP sessions over every key (ARCANE_MCP_HTTP_MAX_SESSIONS)")
	fs.IntVar(&c.HTTPMaxConcurrentRequests, "http-max-concurrent-requests", c.HTTPMaxConcurrentRequests, "HTTP POST and DELETE requests served at once (ARCANE_MCP_HTTP_MAX_CONCURRENT_REQUESTS)")
	fs.Int64Var(&c.HTTPMaxBodyBytes, "http-max-body-bytes", c.HTTPMaxBodyBytes, "largest HTTP request body in bytes (ARCANE_MCP_HTTP_MAX_BODY_BYTES)")
	lists.origins = fs.String("http-trusted-origins", strings.Join(c.HTTPTrustedOrigins, ","), "comma-separated browser origins allowed cross-origin, * for any (ARCANE_MCP_HTTP_TRUSTED_ORIGINS)")
	lists.hosts = fs.String("http-allowed-hosts", strings.Join(c.HTTPAllowedHosts, ","), "comma-separated Host names or host:port /mcp answers, empty for any (ARCANE_MCP_HTTP_ALLOWED_HOSTS)")
	fs.BoolVar(&c.HTTPStateless, "http-stateless", c.HTTPStateless, "stateless Streamable HTTP: no sessions, each POST stands alone, GET and DELETE answer 405 (ARCANE_MCP_HTTP_STATELESS)")
	bindHTTPAuthFlags(fs, &c.HTTPAuthConfig)
	bindInstanceFlags(fs, &c.InstanceConfig)
	bindEndpointFlags(fs, &c.EndpointConfig)
	bindListenerFlags(fs, &c.ListenerConfig)
	bindDiscoveryFlags(fs, &c.DiscoveryConfig)
	fs.StringVar(&c.LogLevel, "log-level", c.LogLevel, "debug, info, warn or error (ARCANE_MCP_LOG_LEVEL)")
	fs.String(EnvFileFlag, "", "dotenv file to load besides ~/"+EnvFileName+", the same setting as the variable and winning over it ("+EnvFileVar+")")
	lists.exclude = fs.String("exclude-tools", strings.Join(c.Exclude, ","), "comma-separated action IDs, domains or tool names to hide (ARCANE_MCP_EXCLUDE_TOOLS)")
	return fs, lists
}

// Usage writes the --help text: the flags with their defaults, then every
// environment variable.
func Usage(w io.Writer) {
	c := &Config{
		EnvironmentID: DefaultEnvironmentID, Surface: SurfaceDynamic, LogLevel: DefaultLogLevel,
		Elicitation: true, ElicitationTimeout: DefaultElicitationTimeout, ActionTimeout: DefaultActionTimeout, AuditLog: true,
		HTTPMaxAPIKeys: DefaultHTTPMaxAPIKeys, HTTPAPIKeyIdleTimeout: DefaultHTTPAPIKeyIdleTimeout,
		HTTPSessionIdleTimeout: DefaultHTTPSessionIdleTimeout, HTTPMaxSessions: DefaultHTTPMaxSessions,
		HTTPMaxConcurrentRequests: DefaultHTTPMaxConcurrentRequests, HTTPMaxBodyBytes: DefaultHTTPMaxBodyBytes,
		HTTPAuthConfig: defaultHTTPAuth(), ListenerConfig: defaultListener(), DiscoveryConfig: defaultDiscovery(),
	}
	fs, _ := flagSet(c)
	fs.SetOutput(w)
	_, _ = fmt.Fprint(w, "Usage: arcane-mcp [flags]\n       arcane-mcp --version\n       arcane-mcp --probe [--ready] [--timeout 3s]   (health check of the HTTP listener; exits 0 or 1)\n\n"+
		"MCP server for Arcane. Serves stdio by default, Streamable HTTP with --http.\n"+
		"Flags override environment variables, which override the file ARCANE_MCP_ENV_FILE (--env-file) names,\n"+
		"which overrides ~/.arcane-mcp.env. A .env in the working directory is never loaded.\n\nFlags:\n")
	fs.PrintDefaults()
	_, _ = fmt.Fprint(w, "\nEnvironment variables:\n")
	for _, v := range Variables {
		def := ""
		if v.Default != "" {
			def = " (default " + v.Default + ")"
		}
		_, _ = fmt.Fprintf(w, "  %s\n    \t%s%s\n", v.Name, v.Usage, def)
	}
}

// Validate checks the configuration. An empty LogLevel is the default.
func (c *Config) Validate() error {
	var errs []error
	switch c.Surface {
	case SurfaceDynamic, SurfaceMeta, SurfaceIndividual:
	default:
		errs = append(errs, fmt.Errorf("tool surface %s must be dynamic, meta or individual", quoted(c.Surface)))
	}
	if c.ArcaneURL == "" && !c.HTTPEndpoint {
		errs = append(errs, errors.New("ARCANE_URL is required"))
	}
	errs = append(errs, c.validateInstances()...)
	if c.HTTPAddr == "" && c.APIKey == "" && (c.Username == "" || c.Password == "") {
		errs = append(errs, errors.New("ARCANE_API_KEY, or ARCANE_USERNAME and ARCANE_PASSWORD, are required in stdio mode"))
	}
	if c.MaxDownloadBytes <= 0 {
		errs = append(errs, errors.New("ARCANE_MCP_MAX_DOWNLOAD_BYTES must be positive"))
	}
	if c.Timeout <= 0 {
		errs = append(errs, errors.New("ARCANE_MCP_TIMEOUT must be positive"))
	}

	switch {
	case c.ActionTimeout <= 0:
		errs = append(errs, errors.New("ARCANE_MCP_ACTION_TIMEOUT must be positive"))
	case c.ActionTimeout < c.Timeout:
		errs = append(errs, fmt.Errorf("ARCANE_MCP_ACTION_TIMEOUT (%s) must not be shorter than ARCANE_MCP_TIMEOUT (%s)", c.ActionTimeout, c.Timeout))
	}
	if c.ElicitationTimeout <= 0 {
		errs = append(errs, errors.New("ARCANE_MCP_ELICITATION_TIMEOUT must be positive"))
	}
	if c.LogLevel != "" && !validLogLevel(c.LogLevel) {
		errs = append(errs, fmt.Errorf("ARCANE_MCP_LOG_LEVEL %s must be debug, info, warn or error", quoted(c.LogLevel)))
	}
	if c.HTTPAddr != "" {
		errs = append(errs, c.validateHTTP()...)
	}
	if errs != nil {
		return fmt.Errorf("config: %w", errors.Join(errs...))
	}
	return nil
}

// validateHTTP checks the Streamable HTTP settings. A malformed trusted
// origin is an error rather than silently dropped, so the server never starts
// believing an origin is trusted when it is not.
func (c *Config) validateHTTP() []error {
	var errs []error
	positive := []struct {
		name string
		n    int64
	}{
		{"ARCANE_MCP_HTTP_MAX_API_KEYS", int64(c.HTTPMaxAPIKeys)},
		{"ARCANE_MCP_HTTP_MAX_SESSIONS", int64(c.HTTPMaxSessions)},
		{"ARCANE_MCP_HTTP_MAX_CONCURRENT_REQUESTS", int64(c.HTTPMaxConcurrentRequests)},
		{"ARCANE_MCP_HTTP_MAX_BODY_BYTES", c.HTTPMaxBodyBytes},
	}
	for _, p := range positive {
		if p.n <= 0 {
			errs = append(errs, fmt.Errorf("%s must be positive", p.name))
		}
	}
	if c.HTTPAPIKeyIdleTimeout < 0 {
		errs = append(errs, errors.New("ARCANE_MCP_HTTP_API_KEY_IDLE_TIMEOUT must not be negative"))
	}
	if c.HTTPSessionIdleTimeout < 0 {
		errs = append(errs, errors.New("ARCANE_MCP_HTTP_SESSION_IDLE_TIMEOUT must not be negative"))
	}
	probe := http.NewCrossOriginProtection()
	for i, origin := range c.HTTPTrustedOrigins {
		if origin == "*" {
			continue
		}
		err := probe.AddTrustedOrigin(origin)
		switch {
		case err == nil:
		case secretSign(origin) != "":
			// The library's error quotes the origin.
			errs = append(errs, fmt.Errorf("ARCANE_MCP_HTTP_TRUSTED_ORIGINS entry %d: %s is not an origin (give scheme://host or scheme://host:port, such as https://app.example.com)", i+1, quoted(origin)))
		default:
			errs = append(errs, fmt.Errorf("ARCANE_MCP_HTTP_TRUSTED_ORIGINS: %w", err))
		}
	}
	for i, host := range c.HTTPAllowedHosts {
		if err := checkHost(host); err != nil {
			errs = append(errs, fmt.Errorf("ARCANE_MCP_HTTP_ALLOWED_HOSTS entry %d: %w", i+1, err))
		}
	}
	errs = append(errs, c.validateHTTPAuth()...)
	errs = append(errs, c.validateEndpoint()...)
	errs = append(errs, c.validateDiscovery()...)
	errs = append(errs, c.validateListener()...)
	return errs
}

// checkHost accepts a host name or IP address, optionally with a port: what
// a Host header carries, not a URL.
func checkHost(host string) error {
	notHost := fmt.Errorf("%s is not a host name (give the Host clients send, such as mcp.example.com or mcp.example.com:8080, not a URL)", quoted(host))
	if strings.ContainsAny(host, "/@?# \t") {
		return notHost
	}
	name := host
	if h, port, err := net.SplitHostPort(host); err == nil {
		if n, perr := strconv.Atoi(port); perr != nil || n < 1 || n > 65535 {
			return fmt.Errorf("%s: the port must be a number from 1 to 65535", quoted(host))
		}
		name = h
	}
	if strings.Trim(name, "[]") == "" {
		return notHost
	}
	return nil
}

// env reads a string setting: a value that is empty or only whitespace is
// the same as no value (def), as every other kind of setting already reads
// it. Desktop extensions and registry clients pass an empty string for a
// field a user cleared; no setting means anything by an empty value.
func env(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

// envSwitch reads an on/off environment variable: unset or empty is def,
// strconv.ParseBool's values and yes/no/on/off are read, and anything else
// is an error.
func envSwitch(key string, def bool) (bool, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return def, nil
	}
	b, ok := parseSwitch(raw)
	if !ok {
		return false, badSetting(key, fmt.Errorf("%s=%s is not on or off (use true/false, 1/0, yes/no or on/off)", key, quoted(raw)))
	}
	return b, nil
}

// parseSwitch reads strconv.ParseBool's values and yes/no/on/off; ok is
// false for anything else.
func parseSwitch(raw string) (value, ok bool) {
	switch strings.ToLower(raw) {
	case "yes", "on":
		return true, true
	case "no", "off":
		return false, true
	}
	b, err := strconv.ParseBool(raw)
	return b, err == nil
}

// envInt reads a whole number of bytes; unset or empty is def.
func envInt(key string, def int64) (int64, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return def, nil
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return def, notWhole(key, raw, err)
	}
	return n, nil
}

// envCount is envInt for a setting held in an int: a number past the
// platform's int (32 bits on some) is refused, as its flag refuses it, and
// never wrapped into another one, which could turn a limit off.
func envCount(key string, def int) (int, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return def, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return def, notWhole(key, raw, err)
	}
	return n, nil
}

// notWhole is the error of a value strconv could not read as a whole number.
func notWhole(key, raw string, err error) error {
	if errors.Is(err, strconv.ErrRange) {
		return badSetting(key, fmt.Errorf("%s=%s is out of range", key, quoted(raw)))
	}
	return badSetting(key, fmt.Errorf("%s=%s is not a whole number", key, quoted(raw)))
}

// envDuration reads a Go duration; unset or empty is def.
func envDuration(key string, def time.Duration) (time.Duration, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return def, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		return def, badSetting(key, fmt.Errorf("%s=%s is not a duration (use a unit: 90s, 5m, 1h30m)", key, quoted(raw)))
	}
	return d, nil
}

func splitList(s string) []string {
	var out []string
	for p := range strings.SplitSeq(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// --- HTTP authentication, auth-failure budget and rate limit (D24) ---

// HTTP authentication modes (ARCANE_MCP_HTTP_AUTH).
const (
	// HTTPAuthToken: the Bearer token is the shared ARCANE_MCP_HTTP_TOKEN
	// (when set) and each client brings its Arcane key in X-Arcane-API-Key,
	// or runs as ARCANE_API_KEY or the login.
	HTTPAuthToken = "token"
	// HTTPAuthAPIKey: the Bearer token is the caller's own Arcane API key,
	// checked against Arcane before it is served.
	HTTPAuthAPIKey = "apikey"
)

// Defaults of the HTTP authentication settings.
const (
	// DefaultHTTPAuthCacheTTL is ARCANE_MCP_HTTP_AUTH_CACHE_TTL: how long an
	// Arcane key Arcane accepted is served without asking Arcane again.
	DefaultHTTPAuthCacheTTL = 5 * time.Minute
	// DefaultHTTPAuthMaxFailures is ARCANE_MCP_HTTP_AUTH_MAX_FAILURES: failed
	// authentications one client address may make within the window before
	// it is refused with 429 for the rest of it.
	DefaultHTTPAuthMaxFailures = 10
	// DefaultHTTPAuthFailureWindow is ARCANE_MCP_HTTP_AUTH_FAILURE_WINDOW.
	DefaultHTTPAuthFailureWindow = time.Minute
	// DefaultHTTPAuthNetworkFactor is ARCANE_MCP_HTTP_AUTH_NETWORK_FACTOR:
	// an IPv6 /48 is blocked after this many times
	// ARCANE_MCP_HTTP_AUTH_MAX_FAILURES refused credentials in one window,
	// across all of its /64s (D24).
	DefaultHTTPAuthNetworkFactor = 10
	// DefaultHTTPRateLimitBurst is ARCANE_MCP_HTTP_RATE_LIMIT_BURST: the
	// requests one key may make at once before ARCANE_MCP_HTTP_RATE_LIMIT_RPS
	// paces it.
	DefaultHTTPRateLimitBurst = 40
)

// HTTPAuthConfig is the part of Config about who may use the HTTP transport
// and how fast.
type HTTPAuthConfig struct {
	// HTTPAuth is HTTPAuthToken or HTTPAuthAPIKey.
	HTTPAuth string
	// HTTPAuthCacheTTL is how long a key Arcane accepted is trusted without
	// asking again (apikey mode).
	HTTPAuthCacheTTL time.Duration
	// HTTPAuthMaxFailures failed authentications per client address and
	// window are allowed (0: no budget).
	HTTPAuthMaxFailures int
	// HTTPAuthFailureWindow is the window of HTTPAuthMaxFailures.
	HTTPAuthFailureWindow time.Duration
	// HTTPAuthNetworkFactor sizes the IPv6 /48 aggregate of that budget:
	// HTTPAuthNetworkFactor × HTTPAuthMaxFailures refused credentials per
	// /48 and window (0: no aggregate).
	HTTPAuthNetworkFactor int
	// HTTPTrustedProxies are the peers (addresses or CIDR ranges) whose
	// HTTPTrustedProxyHeader names the client address; set together.
	HTTPTrustedProxies []string
	// HTTPTrustedProxyHeader is the header those proxies put the client
	// address in (X-Forwarded-For, X-Real-IP...).
	HTTPTrustedProxyHeader string
	// HTTPRateLimitRPS is the sustained requests per second of one Arcane
	// key (0: no limit).
	HTTPRateLimitRPS float64
	// HTTPRateLimitBurst is the bucket of that limit.
	HTTPRateLimitBurst int
}

// defaultHTTPAuth is HTTPAuthConfig with nothing set.
func defaultHTTPAuth() HTTPAuthConfig {
	return HTTPAuthConfig{
		HTTPAuth:              HTTPAuthToken,
		HTTPAuthCacheTTL:      DefaultHTTPAuthCacheTTL,
		HTTPAuthMaxFailures:   DefaultHTTPAuthMaxFailures,
		HTTPAuthFailureWindow: DefaultHTTPAuthFailureWindow,
		HTTPAuthNetworkFactor: DefaultHTTPAuthNetworkFactor,
		HTTPRateLimitBurst:    DefaultHTTPRateLimitBurst,
	}
}

// httpAuthVariables document the variables of HTTPAuthConfig; --help lists
// them before the log level.
var httpAuthVariables = []Variable{
	{"ARCANE_MCP_HTTP_AUTH", HTTPAuthToken, "token: the Bearer is ARCANE_MCP_HTTP_TOKEN and the Arcane key travels in X-Arcane-API-Key; apikey: the Bearer is the caller's Arcane API key, checked against Arcane (no ARCANE_MCP_HTTP_TOKEN, ARCANE_API_KEY or login allowed)"},
	{"ARCANE_MCP_HTTP_AUTH_CACHE_TTL", DefaultHTTPAuthCacheTTL.String(), "apikey mode: how long a key Arcane accepted is served before Arcane is asked again"},
	{"ARCANE_MCP_HTTP_AUTH_MAX_FAILURES", strconv.Itoa(DefaultHTTPAuthMaxFailures), "failed authentications per client address and window before it is refused with 429 (0: no limit)"},
	{"ARCANE_MCP_HTTP_AUTH_FAILURE_WINDOW", DefaultHTTPAuthFailureWindow.String(), "window of ARCANE_MCP_HTTP_AUTH_MAX_FAILURES"},
	{"ARCANE_MCP_HTTP_AUTH_NETWORK_FACTOR", strconv.Itoa(DefaultHTTPAuthNetworkFactor), "an IPv6 /48 is refused with 429 after this many times ARCANE_MCP_HTTP_AUTH_MAX_FAILURES refused credentials in one window, across its /64s (0: no /48 limit)"},
	{"ARCANE_MCP_HTTP_TRUSTED_PROXIES", "", "comma-separated proxy addresses or CIDR ranges whose ARCANE_MCP_HTTP_TRUSTED_PROXY_HEADER names the client address (set both or neither)"},
	{"ARCANE_MCP_HTTP_TRUSTED_PROXY_HEADER", "", "header those proxies put the client address in, such as X-Forwarded-For or X-Real-IP"},
	{"ARCANE_MCP_HTTP_RATE_LIMIT_RPS", "0", "sustained requests per second of one Arcane key (0: no limit)"},
	{"ARCANE_MCP_HTTP_RATE_LIMIT_BURST", strconv.Itoa(DefaultHTTPRateLimitBurst), "requests one Arcane key may make at once before the rate limit paces it"},
}

func init() {
	at := len(Variables)
	for i, v := range Variables {
		if v.Name == "ARCANE_MCP_LOG_LEVEL" {
			at = i
			break
		}
	}
	Variables = slices.Insert(Variables, at, httpAuthVariables...)
}

// httpAuthFromEnvironment reads HTTPAuthConfig; like every other setting, a
// value that cannot be read is an error.
func httpAuthFromEnvironment() (HTTPAuthConfig, error) {
	var errs []error
	c := defaultHTTPAuth()
	c.HTTPAuth = env("ARCANE_MCP_HTTP_AUTH", HTTPAuthToken)
	var err error
	c.HTTPAuthCacheTTL, err = envDuration("ARCANE_MCP_HTTP_AUTH_CACHE_TTL", DefaultHTTPAuthCacheTTL)
	errs = append(errs, err)
	c.HTTPAuthMaxFailures, err = envCount("ARCANE_MCP_HTTP_AUTH_MAX_FAILURES", DefaultHTTPAuthMaxFailures)
	errs = append(errs, err)
	c.HTTPAuthFailureWindow, err = envDuration("ARCANE_MCP_HTTP_AUTH_FAILURE_WINDOW", DefaultHTTPAuthFailureWindow)
	errs = append(errs, err)
	c.HTTPAuthNetworkFactor, err = envCount("ARCANE_MCP_HTTP_AUTH_NETWORK_FACTOR", DefaultHTTPAuthNetworkFactor)
	errs = append(errs, err)
	c.HTTPTrustedProxies = splitList(env("ARCANE_MCP_HTTP_TRUSTED_PROXIES", ""))
	c.HTTPTrustedProxyHeader = env("ARCANE_MCP_HTTP_TRUSTED_PROXY_HEADER", "")
	c.HTTPRateLimitRPS, err = envFloat("ARCANE_MCP_HTTP_RATE_LIMIT_RPS", 0)
	errs = append(errs, err)
	c.HTTPRateLimitBurst, err = envCount("ARCANE_MCP_HTTP_RATE_LIMIT_BURST", DefaultHTTPRateLimitBurst)
	errs = append(errs, err)
	return c, errors.Join(errs...)
}

// envFloat reads a number; unset or empty is def.
func envFloat(key string, def float64) (float64, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return def, nil
	}
	f, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return def, badSetting(key, fmt.Errorf("%s=%s is not a number", key, quoted(raw)))
	}
	return f, nil
}

// bindHTTPAuthFlags adds the flags of HTTPAuthConfig to fs.
func bindHTTPAuthFlags(fs *flag.FlagSet, c *HTTPAuthConfig) {
	fs.StringVar(&c.HTTPAuth, "http-auth", c.HTTPAuth, "HTTP authentication: token or apikey, where the Bearer is the caller's Arcane API key (ARCANE_MCP_HTTP_AUTH)")
	fs.DurationVar(&c.HTTPAuthCacheTTL, "http-auth-cache-ttl", c.HTTPAuthCacheTTL, "apikey mode: how long a key Arcane accepted is served before asking again (ARCANE_MCP_HTTP_AUTH_CACHE_TTL)")
	fs.IntVar(&c.HTTPAuthMaxFailures, "http-auth-max-failures", c.HTTPAuthMaxFailures, "failed authentications per client address and window before 429, 0 for no limit (ARCANE_MCP_HTTP_AUTH_MAX_FAILURES)")
	fs.DurationVar(&c.HTTPAuthFailureWindow, "http-auth-failure-window", c.HTTPAuthFailureWindow, "window of the failed authentications (ARCANE_MCP_HTTP_AUTH_FAILURE_WINDOW)")
	fs.IntVar(&c.HTTPAuthNetworkFactor, "http-auth-network-factor", c.HTTPAuthNetworkFactor, "an IPv6 /48 is refused after this many times the per-address limit in refused credentials, 0 for no /48 limit (ARCANE_MCP_HTTP_AUTH_NETWORK_FACTOR)")
	fs.Func("http-trusted-proxies", "comma-separated proxy addresses or CIDR ranges whose trusted header names the client (ARCANE_MCP_HTTP_TRUSTED_PROXIES)", func(v string) error {
		c.HTTPTrustedProxies = splitList(v)
		return nil
	})
	fs.StringVar(&c.HTTPTrustedProxyHeader, "http-trusted-proxy-header", c.HTTPTrustedProxyHeader, "header the trusted proxies put the client address in (ARCANE_MCP_HTTP_TRUSTED_PROXY_HEADER)")
	fs.Float64Var(&c.HTTPRateLimitRPS, "http-rate-limit-rps", c.HTTPRateLimitRPS, "sustained requests per second of one Arcane key, 0 for no limit (ARCANE_MCP_HTTP_RATE_LIMIT_RPS)")
	fs.IntVar(&c.HTTPRateLimitBurst, "http-rate-limit-burst", c.HTTPRateLimitBurst, "requests one Arcane key may make at once (ARCANE_MCP_HTTP_RATE_LIMIT_BURST)")
}

// validateHTTPAuth checks HTTPAuthConfig against the rest of the
// configuration. A setting the chosen mode would ignore is an error, not a
// silent no-op: in apikey mode the Bearer is the caller's key, so a shared
// token, a configured key or a login would never be used, and an operator
// who set one expects it to be.
func (c *Config) validateHTTPAuth() []error {
	errs := c.validateAuthMode()
	if c.HTTPAuthCacheTTL <= 0 {
		errs = append(errs, errors.New("ARCANE_MCP_HTTP_AUTH_CACHE_TTL must be positive"))
	}
	errs = append(errs, c.validateAuthBudget()...)
	errs = append(errs, c.validateTrustedProxies()...)
	if c.HTTPAuth == HTTPAuthToken && c.HTTPAuthCacheTTL != DefaultHTTPAuthCacheTTL {
		errs = append(errs, errors.New("ARCANE_MCP_HTTP_AUTH_CACHE_TTL applies only to ARCANE_MCP_HTTP_AUTH=apikey; unset it or set the mode"))
	}
	if c.HTTPAuthMaxFailures == 0 && !c.DiscoveryRateLimited() && len(c.HTTPTrustedProxies) > 0 {
		errs = append(errs, errors.New("ARCANE_MCP_HTTP_TRUSTED_PROXIES only decides whom the auth-failure budget and the server card's rate limit charge; ARCANE_MCP_HTTP_AUTH_MAX_FAILURES=0 turns off the first, and ARCANE_MCP_HTTP_DISCOVERY_RATE_LIMIT_RPS=0 or ARCANE_MCP_HTTP_SERVER_CARD=off the second; unset one of them"))
	}
	return append(errs, c.validateRateLimit()...)
}

// validateAuthMode checks the authentication mode, and in apikey mode the
// credentials it would never use.
func (c *Config) validateAuthMode() []error {
	var errs []error
	switch c.HTTPAuth {
	case HTTPAuthToken:
	case HTTPAuthAPIKey:
		if c.HTTPEndpoint {
			// validateEndpoint names what endpoint mode refuses.
			break
		}
		if c.HTTPToken != "" {
			errs = append(errs, errors.New("ARCANE_MCP_HTTP_TOKEN cannot be used with ARCANE_MCP_HTTP_AUTH=apikey: the Bearer token is then each caller's Arcane API key; unset one of them"))
		}
		if c.APIKey != "" || c.Username != "" || c.Password != "" {
			errs = append(errs, errors.New("ARCANE_API_KEY, ARCANE_USERNAME and ARCANE_PASSWORD cannot be used with ARCANE_MCP_HTTP_AUTH=apikey: every caller runs as the Arcane key it sends, never as the server's; unset them"))
		}
	default:
		errs = append(errs, fmt.Errorf("ARCANE_MCP_HTTP_AUTH %s must be token or apikey", quoted(c.HTTPAuth)))
	}
	return errs
}

// validateRateLimit checks the rate limit of one Arcane key's requests.
func (c *Config) validateRateLimit() []error {
	var errs []error
	if c.HTTPRateLimitRPS < 0 || math.IsNaN(c.HTTPRateLimitRPS) || math.IsInf(c.HTTPRateLimitRPS, 0) {
		errs = append(errs, errors.New("ARCANE_MCP_HTTP_RATE_LIMIT_RPS must be a number, 0 or more"))
	}
	if c.HTTPRateLimitBurst < 0 || (c.HTTPRateLimitRPS > 0 && c.HTTPRateLimitBurst < 1) {
		errs = append(errs, errors.New("ARCANE_MCP_HTTP_RATE_LIMIT_BURST must be at least 1 when ARCANE_MCP_HTTP_RATE_LIMIT_RPS is set"))
	}
	return errs
}

// validateAuthBudget checks the numbers of the auth-failure budget.
func (c *Config) validateAuthBudget() []error {
	var errs []error
	if c.HTTPAuthMaxFailures < 0 {
		errs = append(errs, errors.New("ARCANE_MCP_HTTP_AUTH_MAX_FAILURES must not be negative"))
	}
	if c.HTTPAuthFailureWindow <= 0 {
		errs = append(errs, errors.New("ARCANE_MCP_HTTP_AUTH_FAILURE_WINDOW must be positive"))
	}
	if c.HTTPAuthNetworkFactor < 0 {
		errs = append(errs, errors.New("ARCANE_MCP_HTTP_AUTH_NETWORK_FACTOR must not be negative (0 turns the /48 limit off)"))
	}
	return errs
}

// validateTrustedProxies checks that the trusted proxies and their header
// come together (a header believed from anyone lets every caller pick the
// address its failures are charged to; proxies without a header would be
// ignored), that both parse, and that the proxies suit the listener: a
// unix socket's callers have no address, so only the "unix" entry trusts
// them, and on a TCP listener "unix" trusts nobody. Either mismatch would
// silently charge every caller to one shared budget (the socket's, or the
// proxy's address), so one typo becomes a lockout.
func (c *Config) validateTrustedProxies() []error {
	var errs []error
	if (len(c.HTTPTrustedProxies) == 0) != (c.HTTPTrustedProxyHeader == "") {
		errs = append(errs, errors.New("ARCANE_MCP_HTTP_TRUSTED_PROXIES and ARCANE_MCP_HTTP_TRUSTED_PROXY_HEADER must be set together"))
	}
	_, socket := IsUnixSocket(c.HTTPAddr)
	hasUnix := slices.Contains(c.HTTPTrustedProxies, TrustedProxyUnix)
	switch {
	case socket && len(c.HTTPTrustedProxies) > 0 && !hasUnix:
		errs = append(errs, errors.New("ARCANE_MCP_HTTP_TRUSTED_PROXIES lists addresses but not unix, and ARCANE_MCP_HTTP_ADDR is a unix socket, whose callers have no address: the header would never be believed and every caller would share one auth-failure budget; add unix (a reverse proxy on the same host)"))
	case !socket && hasUnix:
		errs = append(errs, errors.New("ARCANE_MCP_HTTP_TRUSTED_PROXIES lists unix, but ARCANE_MCP_HTTP_ADDR is a TCP address, where unix trusts nobody; list the proxy's address instead, or listen on a unix socket"))
	}
	for _, p := range c.HTTPTrustedProxies {
		if p == TrustedProxyUnix {
			continue
		}
		if prefix, err := netip.ParsePrefix(p); err == nil {
			if prefix.Addr().Is4In6() && prefix.Bits() < 96 {
				errs = append(errs, fmt.Errorf("ARCANE_MCP_HTTP_TRUSTED_PROXIES: %q is an IPv4-mapped range wider than /96; give the IPv4 range instead", p))
			}
			continue
		}
		if _, err := netip.ParseAddr(p); err != nil {
			errs = append(errs, fmt.Errorf("ARCANE_MCP_HTTP_TRUSTED_PROXIES: %s is neither an IP address nor a CIDR range", quoted(p)))
		}
	}
	if h := c.HTTPTrustedProxyHeader; h != "" {
		switch {
		case !validHeaderName(h):
			errs = append(errs, fmt.Errorf("ARCANE_MCP_HTTP_TRUSTED_PROXY_HEADER %s is not a header name", quoted(h)))
		case strings.EqualFold(h, "Forwarded"):
			errs = append(errs, errors.New("ARCANE_MCP_HTTP_TRUSTED_PROXY_HEADER: Forwarded (RFC 7239) is not supported; use a header that carries plain addresses, such as X-Forwarded-For or X-Real-IP"))
		}
	}
	return errs
}

// validHeaderName reports whether s is an HTTP field name (an RFC 9110
// token).
func validHeaderName(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r > unicode.MaxASCII || (!unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("!#$%&'*+-.^_`|~", r)) {
			return false
		}
	}
	return true
}

// ---------------------------------------------------------------------------
// Icons.

// iconsVariable turns off every icon the server sends (the server's own and
// those of its tools, prompts and resources): an escape hatch for a client
// that refuses data: URI icons. Like the other switches, a value that is not
// on or off stops the server.
const (
	iconsVariable = "ARCANE_MCP_ICONS"
	iconsUsage    = "send the brand icon with the server, tools, prompts and resources; off for a client that refuses data: URI icons (on/off)"
)

// --- Several Arcane instances (D28) ---

// Instance is one Arcane instance of ARCANE_URL with its credentials.
type Instance struct {
	// Name is its name in ARCANE_URL ("name=url"); "" for a single bare URL.
	Name string
	// URL is its base URL.
	URL string
	// APIKey is the operator's key for it (ARCANE_API_KEY, or its entry in
	// a name=key list); "" for none.
	APIKey string
	// EnvironmentID is its default environment (ARCANE_ENVIRONMENT_ID, or
	// its entry in a name=id list).
	EnvironmentID string
}

// InstanceConfig is the part of Config about which Arcane instances are
// served.
type InstanceConfig struct {
	// Instances are the instances of ARCANE_URL, resolved by Load: a single
	// bare URL is one unnamed instance.
	Instances []Instance
	// InstanceChoice (ARCANE_MCP_INSTANCE) names the instance a stdio server
	// serves when ARCANE_URL lists several.
	InstanceChoice string
}

// maxInstanceNameLen bounds an instance name.
const maxInstanceNameLen = 32

func init() {
	at := len(Variables)
	for i, v := range Variables {
		if v.Name == "ARCANE_ENVIRONMENT_ID" {
			at = i + 1
			break
		}
	}
	Variables = slices.Insert(Variables, at, Variable{"ARCANE_MCP_INSTANCE", "", "with several instances in ARCANE_URL, the one a stdio server serves (over HTTP clients pick with X-Arcane-URL)"})
	for i, v := range Variables {
		if v.Name == "ARCANE_URL" {
			Variables[i].Usage = "Arcane server URL (required, except over HTTP, where without it each client names its own Arcane in X-Arcane-URL), or several as name=url,name=url (HTTP clients pick one with X-Arcane-URL)"
		}
	}
}

// bindInstanceFlags adds the flags of InstanceConfig to fs.
func bindInstanceFlags(fs *flag.FlagSet, c *InstanceConfig) {
	fs.StringVar(&c.InstanceChoice, "instance", c.InstanceChoice, "with several instances in ARCANE_URL, the one a stdio server serves (ARCANE_MCP_INSTANCE)")
}

// ValidInstanceName reports whether s can name an instance: lowercase
// letters, digits, '-' and '_', starting with a letter or digit.
func ValidInstanceName(s string) bool {
	if s == "" || len(s) > maxInstanceNameLen {
		return false
	}
	for i, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
		case (r == '-' || r == '_') && i > 0:
		default:
			return false
		}
	}
	return true
}

// parseInstances reads ARCANE_URL: one bare URL (an unnamed instance, as
// before) or a comma-separated list of name=url. Several entries need names;
// names and URLs must be distinct; every URL must be an http or https URL
// with a host. When raw may hold a secret (secretSign) no error quotes any of
// it, and one about a list says which entry it means: a comma in the password
// splits it over two entries, the first without an "@" of its own.
func parseInstances(raw string) ([]Instance, []error) {
	var out []Instance
	var errs []error
	entries := splitList(raw)
	list := instanceList{several: len(entries) > 1, names: map[string]bool{}, urls: map[string]bool{}}
	if sign := secretSign(raw); sign != "" {
		list.notQuoted = "(not quoted: ARCANE_URL has " + sign + ", so it may hold a password or a key)"
	}
	for i, e := range entries {
		where := list.where(i)
		in, err := list.read(e)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", where, err))
			continue
		}
		// An entry listed twice is an error and is kept all the same: what
		// is checked next counts the instances.
		if err = list.add(in); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", where, err))
		}
		out = append(out, in)
	}
	return out, errs
}

// instanceList is what parseInstances knows of the whole ARCANE_URL while it
// reads the entries, and the names and URLs it has read.
type instanceList struct {
	several bool
	// notQuoted says why no error quotes the value, "" when one may.
	notQuoted   string
	names, urls map[string]bool
}

// where is what an error about entry i starts with: its number only when
// the value is one of several that no error may quote.
func (l *instanceList) where(i int) string {
	if l.notQuoted != "" && l.several {
		return fmt.Sprintf("ARCANE_URL entry %d", i+1)
	}
	return "ARCANE_URL"
}

// read reads one entry: name=url, or a bare URL when it is the only one.
//
// A list is checked here in full. A single bare URL is checked here for its
// scheme and host, before the catalog is built, and the rest by the Arcane
// client at start-up, as before.
func (l *instanceList) read(entry string) (Instance, error) {
	name, u, named := strings.Cut(entry, "=")
	check := checkInstanceURL
	if !named || !ValidInstanceName(name) {
		if l.several {
			return Instance{}, l.unnamed(entry)
		}
		name, u, check = "", entry, checkBareURL
	}
	in := Instance{Name: name, URL: strings.TrimSpace(u)}
	if err := check(in.URL, l.notQuoted); err != nil {
		return Instance{}, err
	}
	return in, nil
}

// unnamed is the refusal of a list's entry that is not name=url.
func (l *instanceList) unnamed(entry string) error {
	const rule = "with several instances every entry is name=url (names: lowercase letters, digits, - and _)"
	if l.notQuoted != "" {
		return fmt.Errorf("%s, and this one is not %s", rule, l.notQuoted)
	}
	return fmt.Errorf("%s, not %q", rule, truncateValue(entry))
}

// add records in, and returns an error when its name or its URL (without
// trailing slashes) is listed already.
func (l *instanceList) add(in Instance) error {
	norm := strings.TrimRight(in.URL, "/")
	sameName, sameURL := l.names[in.Name], l.urls[norm]
	l.names[in.Name], l.urls[norm] = true, true
	switch {
	case sameName:
		return fmt.Errorf("the name %q is listed twice", in.Name)
	case sameURL && l.notQuoted != "":
		return fmt.Errorf("the URL is listed twice %s", l.notQuoted)
	case sameURL:
		return fmt.Errorf("%q is listed twice", truncateValue(in.URL))
	}
	return nil
}

// checkBareURL accepts an http or https URL with a host. A value with no
// scheme ("arcane.example.com:3552", which url.Parse reads as the scheme
// "arcane.example.com", or "arcane.example.com", a bare path) is told the
// scheme to add, and one whose scheme is mistyped ("http:/arcane:3552") the
// URL it meant; where neither can be told, no form is suggested. With
// notQuoted set, the error ends with it instead of quoting the value, and of
// the form says only how to start it.
func checkBareURL(raw, notQuoted string) error {
	u, err := url.Parse(raw)
	if err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" {
		return nil
	}
	if notQuoted != "" {
		hint := ""
		if !startsHTTP.MatchString(raw) {
			hint = ": start it with http:// or https://"
		}
		return fmt.Errorf("the URL is not an http or https URL%s %s", hint, notQuoted)
	}
	shown := truncateValue(raw)
	if shown == raw && !strings.Contains(raw, "://") {
		if start := mistypedScheme.FindString(raw); start != "" && namesAHost(raw[len(start):]) {
			scheme := strings.TrimRight(strings.ToLower(start), `:/\`)
			return fmt.Errorf("%q is not an http or https URL: write it as %s://%s", raw, scheme, raw[len(start):])
		}
		if rest := strings.TrimPrefix(raw, "//"); namesAHost(rest) {
			return fmt.Errorf("%q has no scheme: write it as http://%s or https://%s", raw, rest, rest)
		}
	}
	return fmt.Errorf("%q is not an http or https URL", shown)
}

// mistypedScheme matches http or https and what follows it for "://" at the
// start of a value: "http:/arcane", "https:arcane", "http//arcane" or
// "http:\\arcane".
var mistypedScheme = regexp.MustCompile(`^(?i:https?)(?::[/\\]*|//+)`)

// plainHost matches a host written the usual way: a name or an address
// (IPv6 in brackets), and a port when a colon follows it.
var plainHost = regexp.MustCompile(`^(?:\[.+\]|[\pL\pN_][\pL\pN._-]*)(?::\d+)?$`)

// namesAHost reports whether rest, written after "http://" or "https://", is
// a base URL Arcane could be at (url.Parse reads both the same). What is left
// of a mistyped scheme ("http/arcane", "htp//arcane") and a lone number (a
// port without its host) are not a host.
func namesAHost(rest string) bool {
	u, err := url.Parse("https://" + rest)
	if err != nil || strings.HasPrefix(u.Path, "//") || !plainHost.MatchString(u.Host) {
		return false
	}
	name := strings.ToLower(u.Hostname())
	return name != "http" && name != "https" && strings.Trim(name, "0123456789") != ""
}

// checkInstanceURL accepts an http or https URL with a host, and nothing
// that does not belong in a base URL: credentials in it would be logged and
// sent with every request, and a query or fragment would be dropped or mixed
// into every path. notQuoted is as for checkBareURL.
func checkInstanceURL(raw, notQuoted string) error {
	if err := checkBareURL(raw, notQuoted); err != nil {
		return err
	}
	u, _ := url.Parse(raw)
	switch {
	case u.User != nil:
		return errors.New("a listed URL must not carry credentials (user:password@): give the instance's key in ARCANE_API_KEY")
	case u.RawQuery != "" || u.ForceQuery || u.Fragment != "":
		// Its ? or # says that it may hold a secret, so notQuoted is set.
		return errors.New("a listed URL has no query or fragment " + notQuoted)
	}
	return nil
}

// quoted is a setting's value as an error or a warning shows it: in quotes,
// or only why not when it may hold a password or a key (secretSign), as a URL
// or a key given to the wrong setting does.
func quoted(value string) string {
	if sign := secretSign(value); sign != "" {
		return "(not quoted: it has " + sign + ", so it may hold a password or a key)"
	}
	return strconv.Quote(value)
}

// HasAPIKey reports whether s may hold an Arcane API key: they start with
// arc_.
func HasAPIKey(s string) bool { return strings.Contains(strings.ToLower(s), "arc_") }

// secretSign is what in an ARCANE_URL, or in the value of another setting,
// says that it may hold a password, a token or an API key, or "" when nothing
// does. An "@" ends the userinfo, also when it was percent-encoded by
// mistake, and a query or a fragment may carry a token. A value cut before
// its "@" (a line break in a dotenv file, a comma in the password) ends in
// user:password, which is told from host:port by what follows the colon.
func secretSign(raw string) string {
	switch {
	case strings.Contains(raw, "@"):
		return "an @"
	case strings.Contains(raw, "%40"):
		return "a %40"
	case strings.Contains(raw, "?"):
		return "a ?"
	case strings.Contains(raw, "#"):
		return "a #"
	case HasAPIKey(raw):
		return "an arc_"
	}
	if slices.ContainsFunc(splitList(raw), colonWithoutPort) {
		return "a colon that no port follows"
	}
	return ""
}

// colonWithoutPort reports whether the host part of an ARCANE_URL entry has
// a colon followed by something that is not a port. An IPv6 address, in
// brackets or without them, has none.
func colonWithoutPort(entry string) bool {
	rest := instancePrefix.ReplaceAllString(entry, "")
	rest = schemePrefix.ReplaceAllString(rest, "")
	rest = bracketed.ReplaceAllString(rest, "")
	host := rest
	if end := strings.IndexAny(rest, `/\`); end >= 0 {
		host = rest[:end]
	}
	if _, err := netip.ParseAddr(strings.TrimPrefix(host, "[")); err == nil {
		return false
	}
	for i, r := range host {
		if after := rest[i+1:]; r == ':' && after != "" && !startsWithPort.MatchString(after) {
			return true
		}
	}
	return false
}

// The parts of an ARCANE_URL entry colonWithoutPort looks past, a port, and
// a URL that starts as it should.
var (
	instancePrefix = regexp.MustCompile(`^[^/\\:=]*=`)
	schemePrefix   = regexp.MustCompile(`^(?i:(?:https?:[/\\]*)+|h[tps]{1,5}:/+|https?//+|[a-z][a-z0-9+.-]*://+|[/\\]+)`)
	bracketed      = regexp.MustCompile(`^\[[^\]]*\]`)
	startsWithPort = regexp.MustCompile(`^\d{1,5}(?:[/\\]|$)`)
	startsHTTP     = regexp.MustCompile(`^(?i:https?)://`)
)

// truncateValue bounds a configuration value quoted in an error.
func truncateValue(s string) string {
	if len(s) > 80 {
		return s[:80] + "..."
	}
	return s
}

// perInstance reads a setting that is either one value for every instance
// or a name=value list; list is false for a single value. Every name of a
// list must be an instance's.
func perInstance(setting, raw string, instances []Instance) (values map[string]string, list bool, errs []error) {
	known := map[string]bool{}
	for _, in := range instances {
		if in.Name != "" {
			known[in.Name] = true
		}
	}
	entries := splitList(raw)
	if len(entries) == 0 || len(known) == 0 {
		return nil, false, nil
	}
	values = map[string]string{}
	for _, e := range entries {
		name, v, ok := strings.Cut(e, "=")
		if !ok || !known[name] {
			if len(entries) == 1 && !ok {
				return nil, false, nil
			}
			errs = append(errs, fmt.Errorf("%s: an entry of a name=value list must name an instance of ARCANE_URL", setting))
			continue
		}
		if _, dup := values[name]; dup {
			errs = append(errs, fmt.Errorf("%s: the instance %q is listed twice", setting, name))
		}
		values[name] = strings.TrimSpace(v)
	}
	return values, true, errs
}

// resolveInstances returns the instances of the configuration, with their
// keys and default environments, and the errors that stop the server.
func (c *Config) resolveInstances() ([]Instance, []error) {
	instances, errs := parseInstances(c.ArcaneURL)
	if len(instances) == 0 {
		return nil, errs
	}
	keys, keyList, kerrs := perInstance("ARCANE_API_KEY", c.APIKey, instances)
	envs, envList, eerrs := perInstance("ARCANE_ENVIRONMENT_ID", c.EnvironmentID, instances)
	errs = append(append(errs, kerrs...), eerrs...)
	multi := len(instances) > 1
	if multi && !keyList && c.APIKey != "" {
		// A key belongs to one Arcane: sent to the others it would leak.
		errs = append(errs, errors.New("ARCANE_API_KEY: with several instances in ARCANE_URL, give each instance its key as name=key (a single key would be sent to every instance)"))
	}
	for i := range instances {
		in := &instances[i]
		in.APIKey, in.EnvironmentID = c.APIKey, c.EnvironmentID
		if keyList {
			in.APIKey = keys[in.Name]
		}
		if envList {
			in.EnvironmentID = envs[in.Name]
			if in.EnvironmentID == "" {
				in.EnvironmentID = DefaultEnvironmentID
			}
		}
	}
	return instances, errs
}

// envCommaReason is why a default environment with a comma is refused.
const envCommaReason = "has a comma: an environment ID names one environment, and Arcane reads a comma-separated list as several, which every call would refuse. Give one environment ID"

// validateInstances checks ARCANE_URL and what depends on it.
func (c *Config) validateInstances() []error {
	instances, errs := c.resolveInstances()
	if len(instances) == 0 {
		return errs
	}
	multi := len(instances) > 1
	hasLogin := c.Username != "" || c.Password != ""
	for _, in := range instances {
		// The default environment is a path argument of most actions: one
		// with a dot segment would be refused on every call (D51).
		if seg, dot := arcane.HasDotSegment(in.EnvironmentID); dot {
			errs = append(errs, fmt.Errorf(`ARCANE_ENVIRONMENT_ID%s has the segment %s: an environment ID names one environment, so no part of it between "/" or "\" may be "." or ".."`, instanceSuffix(in.Name), seg))
		} else if strings.Contains(in.EnvironmentID, ",") {
			// Arcane reads a comma in the path's environment as a list
			// (since v3.2.0), which every call refuses (D59).
			errs = append(errs, fmt.Errorf("ARCANE_ENVIRONMENT_ID%s %s", instanceSuffix(in.Name), envCommaReason))
		}
	}
	chosen, cerrs := c.checkChoice(instances)
	errs = append(errs, cerrs...)
	if c.HTTPAddr != "" && multi && hasLogin {
		// A password cannot be listed per instance safely, and one login
		// would be sent to every instance.
		errs = append(errs, errors.New("ARCANE_USERNAME and ARCANE_PASSWORD serve one instance: with several in ARCANE_URL over HTTP, use per-instance keys (ARCANE_API_KEY=name=key,...) or the clients' own"))
	}
	if c.HTTPAddr == "" && chosen != nil && chosen.APIKey == "" && (c.Username == "" || c.Password == "") && c.APIKey != "" {
		errs = append(errs, fmt.Errorf("ARCANE_API_KEY has no key for the instance %q, and there is no username and password", chosen.Name))
	}
	return errs
}

// instanceSuffix names an instance in a message: " for the instance "n"",
// or nothing for the one unnamed instance.
func instanceSuffix(name string) string {
	if name == "" {
		return ""
	}
	return fmt.Sprintf(" for the instance %q", name)
}

// checkChoice checks ARCANE_MCP_INSTANCE against the instances and the
// transport, and returns the instance it names.
func (c *Config) checkChoice(instances []Instance) (*Instance, []error) {
	multi := len(instances) > 1
	choice := c.InstanceChoice
	var chosen *Instance
	for i := range instances {
		if choice != "" && instances[i].Name == choice {
			chosen = &instances[i]
		}
	}
	var errs []error
	switch {
	case choice != "" && chosen == nil && (!ValidInstanceName(choice) || HasAPIKey(choice)):
		// A URL or an API key where the name belongs.
		errs = append(errs, errors.New("ARCANE_MCP_INSTANCE is not a name in ARCANE_URL (not quoted: it may be a password or a key)"))
	case choice != "" && chosen == nil:
		errs = append(errs, fmt.Errorf("ARCANE_MCP_INSTANCE %q is not a name in ARCANE_URL", choice))
	case c.HTTPAddr != "" && multi && choice != "":
		errs = append(errs, errors.New("ARCANE_MCP_INSTANCE picks the instance of a stdio server; over HTTP each client picks with the X-Arcane-URL header: unset it"))
	case c.HTTPAddr == "" && multi && choice == "":
		errs = append(errs, errors.New("ARCANE_URL lists several instances and a stdio server serves one: set ARCANE_MCP_INSTANCE to its name"))
	}
	return chosen, errs
}

// applyInstances sets Instances from a valid configuration and, when one
// instance is served (a single one, or a stdio server's choice), its URL,
// key and default environment as ArcaneURL, APIKey and EnvironmentID, so
// that what serves one instance reads them as before. With several over
// HTTP those three are cleared: each request's instance has its own.
func (c *Config) applyInstances() {
	instances, _ := c.resolveInstances()
	c.Instances = instances
	var one *Instance
	switch {
	case len(instances) == 1:
		one = &instances[0]
	case c.HTTPAddr == "":
		for i := range instances {
			if instances[i].Name == c.InstanceChoice {
				one = &instances[i]
			}
		}
	}
	if one == nil {
		c.ArcaneURL, c.APIKey = "", ""
		if !c.HTTPEndpoint {
			// Endpoint mode keeps its one default environment for every
			// client's Arcane.
			c.EnvironmentID = ""
		}
		return
	}
	c.ArcaneURL, c.APIKey, c.EnvironmentID = one.URL, one.APIKey, one.EnvironmentID
}

// firstNonEmpty is a, or b when a is empty.
func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// ---------------------------------------------------------------------------
// Output schemas.

// outputSchemasVariable turns off the output schema every tool declares
// (on by default, D59): each individual tool its action's, each meta tool
// and arcane_execute_action the dispatch schema, find matches their
// action's, arcane_find_action its own result's; with it off no tool
// declares one, find included, and results are left as Arcane sent them. An escape hatch, as
// ARCANE_MCP_ICONS is, for a client that mishandles output schemas. A
// value that is not on or off stops the server.
const (
	outputSchemasVariable = "ARCANE_MCP_OUTPUT_SCHEMAS"
	outputSchemasUsage    = "declare each tool's output schema (each action's, relaxed) and make results fit it; off for a client that mishandles output schemas (on/off)"
)

// --- HTTP listener: TLS, unix socket, drain delay (D32) ---

// DefaultHTTPSocketMode is ARCANE_MCP_HTTP_SOCKET_MODE: owner and group may
// connect to a unix socket listener, others not.
const DefaultHTTPSocketMode = 0o660

// maxHTTPDrainDelay bounds ARCANE_MCP_HTTP_DRAIN_DELAY: a load balancer
// notices a failing readiness probe within seconds, and an orchestrator's
// stop timeout (Docker's default is 10s) cuts a longer delay short anyway.
const maxHTTPDrainDelay = 5 * time.Minute

// TrustedProxyUnix is the ARCANE_MCP_HTTP_TRUSTED_PROXIES entry that trusts
// the connections of a unix socket listener (a reverse proxy on the same
// host), which have no address to list.
const TrustedProxyUnix = "unix"

// ListenerConfig is the part of Config about the HTTP listener itself.
type ListenerConfig struct {
	// HTTPTLSCert and HTTPTLSKey serve HTTPS with that certificate (PEM
	// files, reloaded when they change); both or neither.
	HTTPTLSCert string
	HTTPTLSKey  string
	// HTTPSocketMode is the permission of a unix socket listener.
	HTTPSocketMode os.FileMode
	// HTTPDrainDelay is how long /readyz answers 503 after SIGTERM before
	// the server stops accepting connections.
	HTTPDrainDelay time.Duration
	// HTTPAllowPlaintext is what the operator said about a TCP listener
	// other machines can reach that serves plain HTTP
	// (ARCANE_MCP_HTTP_ALLOW_PLAINTEXT, D52).
	HTTPAllowPlaintext PlaintextHTTP
}

// PlaintextHTTP is ARCANE_MCP_HTTP_ALLOW_PLAINTEXT, which has three values:
// its zero value is unset, so a configuration built without it serves such a
// listener with a warning, as before the setting existed.
type PlaintextHTTP int

const (
	// PlaintextUnset is the default: the listener is served and startup warns.
	PlaintextUnset PlaintextHTTP = iota
	// PlaintextAllowed is true: the operator states that something in front
	// of the listener encrypts the hop: it is served, with a line at INFO.
	PlaintextAllowed
	// PlaintextRefused is false: the hardened mode, which refuses to start
	// such a listener.
	PlaintextRefused
)

// plaintextOf is the setting for a value the operator gave.
func plaintextOf(allowed bool) PlaintextHTTP {
	if allowed {
		return PlaintextAllowed
	}
	return PlaintextRefused
}

// plaintextFlag is --http-allow-plaintext: a boolean flag, so the flag alone
// means true, over the three-valued setting.
type plaintextFlag struct{ p *PlaintextHTTP }

// String is the value as a boolean, true unless the hardened mode is on.
func (f plaintextFlag) String() string {
	return strconv.FormatBool(f.p == nil || *f.p != PlaintextRefused)
}

// Set reads the value as the variable is read (true/false, 1/0, yes/no,
// on/off).
func (f plaintextFlag) Set(v string) error {
	b, ok := parseSwitch(v)
	if !ok {
		return fmt.Errorf("%s is not on or off", quoted(v))
	}
	*f.p = plaintextOf(b)
	return nil
}

// IsBoolFlag makes --http-allow-plaintext with no value mean true.
func (plaintextFlag) IsBoolFlag() bool { return true }

// listenerVariables document ListenerConfig; --help lists them after the
// HTTP authentication settings.
var listenerVariables = []Variable{
	{"ARCANE_MCP_HTTP_TLS_CERT", "", "PEM certificate (chain) to serve HTTPS with, reloaded when the file changes (with ARCANE_MCP_HTTP_TLS_KEY)"},
	{"ARCANE_MCP_HTTP_TLS_KEY", "", "PEM private key of ARCANE_MCP_HTTP_TLS_CERT"},
	{"ARCANE_MCP_HTTP_SOCKET_MODE", "0660", "permission of the unix socket when ARCANE_MCP_HTTP_ADDR is a path (octal)"},
	{"ARCANE_MCP_HTTP_DRAIN_DELAY", "0s", "after SIGTERM, how long /readyz answers 503 before the server stops accepting connections (for load balancers)"},
	{"ARCANE_MCP_HTTP_ALLOW_PLAINTEXT", "", "a TCP listener other machines can reach without TLS: unset warns, true declares that a proxy encrypts the hop (logged at INFO), false refuses to start it"},
}

func init() {
	at := len(Variables)
	for i, v := range Variables {
		if v.Name == "ARCANE_MCP_LOG_LEVEL" {
			at = i
			break
		}
	}
	Variables = slices.Insert(Variables, at, listenerVariables...)
}

// listenerFromEnvironment reads ListenerConfig.
func listenerFromEnvironment() (ListenerConfig, error) {
	c := ListenerConfig{
		HTTPTLSCert: env("ARCANE_MCP_HTTP_TLS_CERT", ""),
		HTTPTLSKey:  env("ARCANE_MCP_HTTP_TLS_KEY", ""),
	}
	var errs []error
	mode, err := parseSocketMode(env("ARCANE_MCP_HTTP_SOCKET_MODE", ""))
	if err != nil {
		errs = append(errs, badSetting("ARCANE_MCP_HTTP_SOCKET_MODE", fmt.Errorf("ARCANE_MCP_HTTP_SOCKET_MODE: %w", err)))
	}
	c.HTTPSocketMode = mode
	c.HTTPDrainDelay, err = envDuration("ARCANE_MCP_HTTP_DRAIN_DELAY", 0)
	errs = append(errs, err)
	if env("ARCANE_MCP_HTTP_ALLOW_PLAINTEXT", "") != "" {
		var allowed bool
		allowed, err = envSwitch("ARCANE_MCP_HTTP_ALLOW_PLAINTEXT", false)
		c.HTTPAllowPlaintext = plaintextOf(allowed)
		errs = append(errs, err)
	}
	return c, errors.Join(errs...)
}

// parseSocketMode reads an octal permission (0660, 660, 0o660); empty is
// the default.
func parseSocketMode(raw string) (os.FileMode, error) {
	if raw == "" {
		return DefaultHTTPSocketMode, nil
	}
	n, err := strconv.ParseUint(strings.TrimPrefix(strings.TrimPrefix(raw, "0o"), "0O"), 8, 32)
	if err != nil || n == 0 || n > 0o777 {
		return DefaultHTTPSocketMode, fmt.Errorf("%s is not an octal permission from 0001 to 0777, such as 0660", quoted(raw))
	}
	return os.FileMode(n), nil
}

// socketModeFlag is the -http-socket-mode flag over a FileMode.
type socketModeFlag struct{ mode *os.FileMode }

func (f socketModeFlag) String() string {
	if f.mode == nil {
		return ""
	}
	return fmt.Sprintf("%04o", uint32(*f.mode))
}

func (f socketModeFlag) Set(s string) error {
	m, err := parseSocketMode(s)
	if err != nil {
		return err
	}
	*f.mode = m
	return nil
}

// tlsCertFlag is the --http-tls-cert flag, which the server and --probe
// (LoadProbeTarget) both take.
const tlsCertFlag = "http-tls-cert"

// bindListenerFlags adds the flags of ListenerConfig to fs.
func bindListenerFlags(fs *flag.FlagSet, c *ListenerConfig) {
	fs.StringVar(&c.HTTPTLSCert, tlsCertFlag, c.HTTPTLSCert, "PEM certificate to serve HTTPS with, reloaded on change (ARCANE_MCP_HTTP_TLS_CERT)")
	fs.StringVar(&c.HTTPTLSKey, "http-tls-key", c.HTTPTLSKey, "PEM private key of the certificate (ARCANE_MCP_HTTP_TLS_KEY)")
	fs.Var(socketModeFlag{&c.HTTPSocketMode}, "http-socket-mode", "permission of the unix socket when the HTTP address is a path, octal (ARCANE_MCP_HTTP_SOCKET_MODE)")
	fs.DurationVar(&c.HTTPDrainDelay, "http-drain-delay", c.HTTPDrainDelay, "after SIGTERM, how long /readyz answers 503 before the server stops accepting (ARCANE_MCP_HTTP_DRAIN_DELAY)")
	fs.Var(plaintextFlag{&c.HTTPAllowPlaintext}, "http-allow-plaintext", "a TCP listener other machines can reach without TLS: alone or true, a proxy encrypts the hop, false refuses to start it (ARCANE_MCP_HTTP_ALLOW_PLAINTEXT)")
}

// defaultListener is ListenerConfig with nothing set.
func defaultListener() ListenerConfig {
	return ListenerConfig{HTTPSocketMode: DefaultHTTPSocketMode}
}

// IsUnixSocket reports whether an HTTP address names a unix socket (a path,
// or unix:<path>), and returns the path. A path is anything with a '/' or,
// on Windows, a '\' (C:\run\mcp.sock); a host:port has neither.
func IsUnixSocket(addr string) (path string, ok bool) {
	if p, found := strings.CutPrefix(addr, "unix:"); found {
		return p, true
	}
	if strings.ContainsRune(addr, '/') || strings.ContainsRune(addr, filepath.Separator) {
		return addr, true
	}
	return "", false
}

// validateListener checks ListenerConfig. The certificate and key are loaded
// here, so a missing, unreadable or mismatched pair stops the server at
// startup rather than at the first TLS handshake.
func (c *Config) validateListener() []error {
	var errs []error
	switch {
	case (c.HTTPTLSCert == "") != (c.HTTPTLSKey == ""):
		errs = append(errs, errors.New("ARCANE_MCP_HTTP_TLS_CERT and ARCANE_MCP_HTTP_TLS_KEY must be set together"))
	case c.HTTPTLSCert != "":
		if _, err := tls.LoadX509KeyPair(c.HTTPTLSCert, c.HTTPTLSKey); err != nil {
			errs = append(errs, fmt.Errorf("ARCANE_MCP_HTTP_TLS_CERT/_KEY: %w", err))
		}
	}
	if c.HTTPDrainDelay < 0 || c.HTTPDrainDelay > maxHTTPDrainDelay {
		errs = append(errs, fmt.Errorf("ARCANE_MCP_HTTP_DRAIN_DELAY must be from 0 to %s", maxHTTPDrainDelay))
	}
	if path, ok := IsUnixSocket(c.HTTPAddr); ok && path == "" {
		errs = append(errs, errors.New("ARCANE_MCP_HTTP_ADDR: unix: needs a socket path"))
	}
	if err := checkListenAddr(c.HTTPAddr); err != nil {
		errs = append(errs, err)
	}
	return errs
}

// checkListenAddr refuses an address that cannot be one and may hold a
// secret: a URL, credentials cut before their "@", or an API key, where the
// address belongs. Listening would fail on it later, with an error that
// quotes it. Every other address is left to the listener.
func checkListenAddr(addr string) error {
	if mayBeListenAddr(addr) {
		return nil
	}
	return errors.New("ARCANE_MCP_HTTP_ADDR is not an address to listen on: give a host and port, such as 127.0.0.1:8080, or the path of a unix socket (not quoted: it may hold a password or a key)")
}

// mayBeListenAddr is checkListenAddr's rule. Any character may be in a
// socket's path and in the zone of an IPv6 address, so nothing in those is a
// sign of a secret; a port is one the listener can read, which may be a name
// (127.0.0.1:http).
func mayBeListenAddr(addr string) bool {
	_, socket := IsUnixSocket(addr)
	switch {
	case startsAsURL.MatchString(addr) && !strings.HasPrefix(addr, "unix:"):
		return false
	case socket:
		return true
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return !HasAPIKey(addr) && !hasURLSign(addr)
	}
	if _, err = net.LookupPort("tcp", port); err != nil { //nolint:noctx // reads the system's list of services, asks no server
		return false
	}
	_, err = netip.ParseAddr(host)
	return err == nil || !hasURLSign(host)
}

// hasURLSign reports whether s has a character no host name has and a URL
// with a secret does.
func hasURLSign(s string) bool {
	return strings.ContainsAny(s, "@?#") || strings.Contains(s, "%40")
}

// startsAsURL matches the start of a URL, also of an http one that lost a
// slash. A scheme has two characters or more: C://run/mcp.sock is a path.
var startsAsURL = regexp.MustCompile(`^(?i:[a-z][a-z0-9+.-]+://|https?:/)`)

// ProbeTarget is what `arcane-mcp --probe` needs to find the local HTTP
// listener: the address, and the certificate when it serves HTTPS.
type ProbeTarget struct {
	Addr    string
	TLSCert string
}

// LoadProbeTarget reads the listener settings the way Load reads them (the
// dotenv files LoadEnvFiles accepts, the environment, then args, which may
// set -http, -http-tls-cert and -env-file), without the rest of the
// configuration: a probe needs no Arcane URL or credential, and must not fail
// on a setting it does not use. It announces nothing: a health check's output
// is not where an operator reads the server's startup.
func LoadProbeTarget(args []string) (ProbeTarget, []string, error) {
	var t ProbeTarget
	fs := flag.NewFlagSet("arcane-mcp --probe", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&t.Addr, "http", "", "")
	fs.StringVar(&t.TLSCert, tlsCertFlag, "", "")
	envFile := fs.String(EnvFileFlag, "", "")
	ready := fs.Bool("ready", false, "")
	timeout := fs.Duration("timeout", 0, "")
	if err := fs.Parse(args); err != nil {
		return ProbeTarget{}, nil, fmt.Errorf("probe: %w", flagError(err))
	}
	// The files are loaded once --env-file is known, and a flag given wins
	// over what they and the environment say, as it does for the server.
	loadEnvFiles(*envFile)
	given := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { given[f.Name] = true })
	if !given["http"] {
		t.Addr = env("ARCANE_MCP_HTTP_ADDR", "")
	}
	if !given[tlsCertFlag] {
		t.TLSCert = env("ARCANE_MCP_HTTP_TLS_CERT", "")
	}
	if err := checkListenAddr(t.Addr); err != nil {
		return ProbeTarget{}, nil, fmt.Errorf("probe: %w", err)
	}
	var rest []string
	if *ready {
		rest = append(rest, "ready")
	}
	if *timeout > 0 {
		rest = append(rest, "timeout="+timeout.String())
	}
	return t, rest, nil
}
