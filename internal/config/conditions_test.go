// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package config_test

import (
	"errors"
	"maps"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
)

// The tests in this file close the conditions gobco showed evaluated one way
// only and the mutants gremlins showed living (make coverage-conditions /
// coverage-mutants PKG=./internal/config).

func TestLoad_DoubleDashH_ReturnsErrHelp(t *testing.T) {
	isolate(t, map[string]string{"ARCANE_MCP_TIMEOUT": "60"}, "")
	if _, err := config.Load([]string{"--h"}); !errors.Is(err, config.ErrHelp) {
		t.Errorf("Load(--h) = %v, want ErrHelp", err)
	}
}

// httpLoad loads an HTTP-mode configuration over env.
func httpLoad(t *testing.T, env map[string]string) error {
	t.Helper()
	all := map[string]string{"ARCANE_URL": "http://a"}
	maps.Copy(all, env)
	isolate(t, all, "")
	_, err := config.Load([]string{"--http", ":8080"})
	return err
}

func TestLoad_HTTPEdgeValues(t *testing.T) {
	long := "n" + strings.Repeat("x", 100)
	tests := []struct {
		name    string
		env     map[string]string
		want    []string // nil: Load succeeds
		notWant []string
	}{
		{"an allowed host whose port is a name", map[string]string{"ARCANE_MCP_HTTP_ALLOWED_HOSTS": "mcp, mcp:http"}, []string{"ARCANE_MCP_HTTP_ALLOWED_HOSTS entry 2: (not quoted: it has a colon that no port follows, so it may hold a password or a key): the port must be a number"}, nil},
		{"an allowed host with port 0", map[string]string{"ARCANE_MCP_HTTP_ALLOWED_HOSTS": "mcp:0"}, []string{`"mcp:0": the port must be a number`}, nil},
		{"allowed hosts with ports 1 and 65535", map[string]string{"ARCANE_MCP_HTTP_ALLOWED_HOSTS": "mcp:1, mcp:65535"}, nil, nil},
		{"an infinite rate", map[string]string{"ARCANE_MCP_HTTP_RATE_LIMIT_RPS": "+Inf"}, []string{`ARCANE_MCP_HTTP_RATE_LIMIT_RPS="+Inf" is not a number`}, nil},
		{"no budget and no proxies", map[string]string{"ARCANE_MCP_HTTP_AUTH_MAX_FAILURES": "0"}, nil, nil},
		{"an IPv4-mapped range of /96 or narrower", map[string]string{"ARCANE_MCP_HTTP_TRUSTED_PROXIES": "::ffff:0:0/96, ::ffff:10.0.0.0/104", "ARCANE_MCP_HTTP_TRUSTED_PROXY_HEADER": "X-Real-IP"}, nil, nil},
		{"a header name with digits", map[string]string{"ARCANE_MCP_HTTP_TRUSTED_PROXIES": "10.0.0.1", "ARCANE_MCP_HTTP_TRUSTED_PROXY_HEADER": "X-Client-IP6"}, nil, nil},
		{"a header name with symbols", map[string]string{"ARCANE_MCP_HTTP_TRUSTED_PROXIES": "10.0.0.1", "ARCANE_MCP_HTTP_TRUSTED_PROXY_HEADER": "X_Real.IP~"}, nil, nil},
		{"a header name with a slash", map[string]string{"ARCANE_MCP_HTTP_TRUSTED_PROXIES": "10.0.0.1", "ARCANE_MCP_HTTP_TRUSTED_PROXY_HEADER": "X/IP"}, []string{"is not a header name"}, nil},
		{"a negative drain delay", map[string]string{"ARCANE_MCP_HTTP_DRAIN_DELAY": "-1s"}, []string{"ARCANE_MCP_HTTP_DRAIN_DELAY must be from 0 to 5m0s"}, nil},
		{"a drain delay of 0", map[string]string{"ARCANE_MCP_HTTP_DRAIN_DELAY": "0s"}, nil, nil},
		{"a drain delay of 5m", map[string]string{"ARCANE_MCP_HTTP_DRAIN_DELAY": "5m"}, nil, nil},
		{"instance names of digits, - and _", map[string]string{"ARCANE_URL": "a1=http://a, b-2=http://b, c_3=http://c, 4d=http://d, z09=http://e"}, nil, nil},
		{"an empty instance name in a list", map[string]string{"ARCANE_URL": "=http://a, b=http://b"}, []string{`not "=http://a"`}, nil},
		{"an instance name starting with - or _", map[string]string{"ARCANE_URL": "-a=http://a, _b=http://b"}, []string{`not "-a=http://a"`, `not "_b=http://b"`}, nil},
		{"an instance name with a character past z", map[string]string{"ARCANE_URL": "a~=http://a, b{=http://b"}, []string{`not "a~=http://a"`, `not "b{=http://b"`}, nil},
		{"an instance name with a character before 0", map[string]string{"ARCANE_URL": "a.b=http://a, c=http://c"}, []string{`not "a.b=http://a"`}, nil},
		{"an instance name of 32 characters", map[string]string{"ARCANE_URL": strings.Repeat("a", 32) + "=http://a, b=http://b"}, nil, nil},
		{"an instance name of 33 characters", map[string]string{"ARCANE_URL": strings.Repeat("a", 33) + "=http://a, b=http://b"}, []string{"every entry is name=url"}, nil},
		{"a listed URL that does not parse", map[string]string{"ARCANE_URL": "a=http://[::1, b=http://b"}, []string{`"http://[::1" is not an http or https URL`}, nil},
		{"a long bad URL is cut in the error", map[string]string{"ARCANE_URL": "a=ftp://" + long + ", b=http://b"}, []string{`"ftp://` + long[:74] + `..." is not`}, []string{long}},
		{"an 80-character bad URL is not cut", map[string]string{"ARCANE_URL": "a=ftp://" + long[:74] + ", b=http://b"}, []string{`"ftp://` + long[:74] + `" is not`}, []string{long[:74] + "..."}},
		{"a single key entry naming another instance", map[string]string{"ARCANE_URL": "a=http://a, b=http://b", "ARCANE_API_KEY": "c=k"}, []string{"ARCANE_API_KEY: an entry of a name=value list must name an instance"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := httpLoad(t, tt.env)
			if tt.want == nil {
				if err != nil {
					t.Fatalf("Load: %v", err)
				}
				return
			}
			checkErrors(t, err, tt.want)
			for _, w := range tt.notWant {
				if strings.Contains(err.Error(), w) {
					t.Errorf("err = %v, want it without %q", err, w)
				}
			}
		})
	}
}

func TestLoad_Stdio_ChosenInstanceWithoutKey(t *testing.T) {
	const two = "home=http://nas:3552, lab=https://lab.example.com/"
	tests := []struct {
		name string
		env  map[string]string
		want string // "" when Load succeeds
	}{
		{"half a login and another instance's key", map[string]string{"ARCANE_USERNAME": "u", "ARCANE_API_KEY": "home=k1"}, `no key for the instance "lab"`},
		{"half a login, the password only", map[string]string{"ARCANE_PASSWORD": "p", "ARCANE_API_KEY": "home=k1"}, `no key for the instance "lab"`},
		{"a login and another instance's key", map[string]string{"ARCANE_USERNAME": "u", "ARCANE_PASSWORD": "p", "ARCANE_API_KEY": "home=k1"}, ""},
		{"no key and no login", nil, "ARCANE_API_KEY, or ARCANE_USERNAME and ARCANE_PASSWORD"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := map[string]string{"ARCANE_URL": two, "ARCANE_MCP_INSTANCE": "lab"}
			maps.Copy(env, tt.env)
			isolate(t, env, "")
			_, err := config.Load(nil)
			if tt.want == "" {
				if err != nil {
					t.Fatalf("Load: %v", err)
				}
				return
			}
			checkErrors(t, err, []string{tt.want})
			if tt.env == nil && strings.Contains(err.Error(), "no key for the instance") {
				t.Errorf("err = %v: without any key the message is the missing credential, not the instance's", err)
			}
		})
	}
}

func TestValidate_RateNotFinite(t *testing.T) {
	for _, rps := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		c := &config.Config{
			ArcaneURL: "http://a", Surface: config.SurfaceMeta, MaxDownloadBytes: 1, Timeout: time.Second,
			ActionTimeout: time.Second, ElicitationTimeout: time.Second, HTTPAddr: ":8080",
		}
		c.HTTPAuth, c.HTTPAuthMaxFailures, c.HTTPAuthFailureWindow, c.HTTPRateLimitBurst = config.HTTPAuthToken, 10, time.Minute, 1
		c.HTTPAuthCacheTTL = config.DefaultHTTPAuthCacheTTL
		c.HTTPRateLimitRPS = rps
		err := c.Validate()
		if err == nil || !strings.Contains(err.Error(), "ARCANE_MCP_HTTP_RATE_LIMIT_RPS must be a number, 0 or more") {
			t.Errorf("Validate with rate %v = %v", rps, err)
		}
	}
}

// TestLoadProbeTarget_ReadsTheServersEnvFiles: the probe finds the listener
// where the server does: a home file that cannot be read (a line past the
// reader's 64 KiB) is skipped as the server skips it, the file --env-file
// names after --probe is loaded, and a flag still wins over every file.
func TestLoadProbeTarget_ReadsTheServersEnvFiles(t *testing.T) {
	isolate(t, nil, "X="+strings.Repeat("v", 70<<10))
	named := filepath.Join(t.TempDir(), "listener.env")
	if err := os.WriteFile(named, []byte("ARCANE_MCP_HTTP_ADDR=127.0.0.1:9\nARCANE_MCP_HTTP_TLS_CERT=/c.pem\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	target, _, err := config.LoadProbeTarget([]string{"--env-file", named, "--http-tls-cert", "/flag.pem"})
	if err != nil {
		t.Fatalf("LoadProbeTarget = %v", err)
	}
	if target.Addr != "127.0.0.1:9" || target.TLSCert != "/flag.pem" {
		t.Errorf("target = %+v, want the named file's address and the flag's certificate", target)
	}
	if _, set := os.LookupEnv("X"); set {
		t.Error("a home file that could not be read set a variable")
	}
}

func TestLoad_ZeroDeadlinesAndRateEdges(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want string // "" when Load succeeds
	}{
		{"an elicitation timeout of 0", map[string]string{"ARCANE_MCP_ELICITATION_TIMEOUT": "0s"}, "ARCANE_MCP_ELICITATION_TIMEOUT must be positive"},
		{"no rate and a burst of 0", map[string]string{"ARCANE_MCP_HTTP_RATE_LIMIT_RPS": "0", "ARCANE_MCP_HTTP_RATE_LIMIT_BURST": "0"}, ""},
		{"a rate with a burst of 1", map[string]string{"ARCANE_MCP_HTTP_RATE_LIMIT_RPS": "1", "ARCANE_MCP_HTTP_RATE_LIMIT_BURST": "1"}, ""},
		{"a socket mode of 0777", map[string]string{"ARCANE_MCP_HTTP_SOCKET_MODE": "0777"}, ""},
		{"a socket mode of 01000", map[string]string{"ARCANE_MCP_HTTP_SOCKET_MODE": "01000"}, "is not an octal permission"},
		{"half a login for several instances over HTTP", map[string]string{"ARCANE_URL": "a=http://a, b=http://b", "ARCANE_USERNAME": "u"}, "ARCANE_USERNAME and ARCANE_PASSWORD serve one instance"},
		{"half a login, the password, for several instances over HTTP", map[string]string{"ARCANE_URL": "a=http://a, b=http://b", "ARCANE_PASSWORD": "p"}, "ARCANE_USERNAME and ARCANE_PASSWORD serve one instance"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := httpLoad(t, tt.env)
			if tt.want == "" {
				if err != nil {
					t.Fatalf("Load: %v", err)
				}
				return
			}
			checkErrors(t, err, []string{tt.want})
		})
	}
}

func TestLoad_DotEnv_BlankLinesAndComments_AreSkipped(t *testing.T) {
	t.Cleanup(func() { _ = os.Unsetenv("#COMMENTED") })
	isolate(t, nil, "\n# a comment\nARCANE_URL=http://a\n\n   \n  # indented comment\n#COMMENTED=1\nARCANE_API_KEY=k\n")
	c, err := config.Load(nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.ArcaneURL != "http://a" || c.APIKey != "k" {
		t.Errorf("url %q key %q", c.ArcaneURL, c.APIKey)
	}
	if v, set := os.LookupEnv("#COMMENTED"); set {
		t.Errorf("a commented-out line set a variable (%q)", v)
	}
}

func TestVariables_InsertedWhereTheUsageDocumentsThem(t *testing.T) {
	index := map[string]int{}
	for i, v := range config.Variables {
		index[v.Name] = i
	}
	if index["ARCANE_MCP_INSTANCE"] != index["ARCANE_ENVIRONMENT_ID"]+1 {
		t.Errorf("ARCANE_MCP_INSTANCE at %d, want right after ARCANE_ENVIRONMENT_ID (%d)", index["ARCANE_MCP_INSTANCE"], index["ARCANE_ENVIRONMENT_ID"])
	}
	if index["ARCANE_MCP_HTTP_ALLOW_PLAINTEXT"] != index["ARCANE_MCP_LOG_LEVEL"]-1 || index["ARCANE_MCP_HTTP_TLS_CERT"] != index["ARCANE_MCP_LOG_LEVEL"]-5 {
		t.Errorf("listener variables at %d..%d, want the five right before ARCANE_MCP_LOG_LEVEL (%d)", index["ARCANE_MCP_HTTP_TLS_CERT"], index["ARCANE_MCP_HTTP_ALLOW_PLAINTEXT"], index["ARCANE_MCP_LOG_LEVEL"])
	}
}

func TestUsage_SocketModeFlagShowsItsDefault(t *testing.T) {
	var b strings.Builder
	config.Usage(&b)
	out := b.String()
	if strings.Contains(out, "panic calling String") {
		t.Errorf("usage reports a panic:\n%s", out)
	}
	_, after, _ := strings.Cut(out, "-http-socket-mode")
	line, _, _ := strings.Cut(after, "\n  -")
	if !strings.Contains(line, "(default 0660)") {
		t.Errorf("the socket-mode flag does not show its default:%s", line)
	}
}
