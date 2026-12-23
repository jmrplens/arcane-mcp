// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/version"
)

// healthResponse is /healthz's JSON form.
type healthResponse struct {
	Status string `json:"status"`
	// Draining is set from SIGTERM until the server stops: /readyz then
	// answers 503 while the process still serves.
	Draining bool   `json:"draining"`
	Version  string `json:"version"`
	Commit   string `json:"commit"`
	Date     string `json:"date"`
	// ConfigDigest identifies the settings that shape what the server does
	// (see configDigest): two replicas with the same digest were started the
	// same way.
	ConfigDigest string `json:"configDigest"`
}

// healthHandler answers /healthz, the liveness probe: 200 while the process
// serves, whatever the state of Arcane. Plain "ok" by default, as always; a
// JSON object with the build and the configuration digest for ?format=json
// or an Accept of application/json alone. It never names a secret, a URL
// or a path.
func healthHandler(cfg *config.Config, draining <-chan struct{}) http.HandlerFunc {
	digest := configDigest(cfg)
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !wantsJSON(r) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ok\n"))
			return
		}
		resp := healthResponse{
			Status: "ok", Version: version.Version, Commit: version.Commit, Date: version.Date, ConfigDigest: digest,
		}
		select {
		case <-draining:
			resp.Draining = true
		default:
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		// A struct of strings and a bool encodes; a write error means the
		// client left after the status was sent, and there is nobody to tell.
		_ = json.NewEncoder(w).Encode(resp) //nolint:errchkjson // see above
	}
}

// wantsJSON reports whether r asks for the JSON form: ?format=json, or an
// Accept of application/json alone. A list (what MCP clients send
// everywhere: "application/json, text/event-stream") keeps the plain answer
// probes and scripts read.
func wantsJSON(r *http.Request) bool {
	if r.URL.Query().Get("format") == "json" {
		return true
	}
	accept := r.Header.Get("Accept")
	if strings.Contains(accept, ",") {
		return false
	}
	mt, _, err := mime.ParseMediaType(strings.TrimSpace(accept))
	return err == nil && mt == "application/json"
}

// digestedSettings are the settings configDigest covers: what changes the
// tools served, how they behave and how the transport is guarded. Never a
// credential (ARCANE_API_KEY, the password, ARCANE_MCP_HTTP_TOKEN: only
// whether one is set), and never a file path or an instance URL, so the
// digest reveals nothing a probe could not already see; instance names are
// in, as /readyz shows them.
type digestedSettings struct {
	Surface, LogLevel, EnvironmentID, Auth string
	Instances, Exclude                     []string
	ReadOnly, SafeMode, Elicitation, Audit bool
	AuditArgNames, Stateless, Icons, Token bool
	OperatorKey, Login, TLS                bool
	MaxDownload, MaxBody                   int64
	Timeout, ActionTimeout, ElicitTimeout  time.Duration
	KeyIdle, SessionIdle, CacheTTL, Window time.Duration
	Drain                                  time.Duration
	MaxKeys, MaxSessions, MaxConcurrent    int
	MaxFailures, Burst, NetworkFactor      int
	RPS                                    float64
	TrustedOrigins, AllowedHosts, Proxies  []string
	ProxyHeader                            string
	SocketMode                             uint32
	ServerCard                             bool
	CardRPS                                float64
	CardBurst                              int
	Endpoint                               bool
	ArcaneNetworks                         []string
	MaxKeysPerClient                       int
}

// configDigest is the first 12 hex digits of the SHA-256 of the digested
// settings, encoded as JSON.
func configDigest(cfg *config.Config) string {
	names := make([]string, 0, len(cfg.Instances))
	for _, in := range cfg.Instances {
		names = append(names, in.Name)
	}
	keyed := cfg.APIKey != ""
	for _, in := range cfg.Instances {
		keyed = keyed || in.APIKey != ""
	}
	s := digestedSettings{
		Surface: cfg.Surface, LogLevel: cfg.LogLevel, EnvironmentID: cfg.EnvironmentID, Auth: authMode(cfg),
		Instances: names, Exclude: cfg.Exclude,
		ReadOnly: cfg.ReadOnly, SafeMode: cfg.SafeMode, Elicitation: cfg.Elicitation, Audit: cfg.AuditLog,
		AuditArgNames: cfg.AuditLogArgNames, Stateless: cfg.HTTPStateless, Icons: !cfg.DisableIcons, Token: cfg.HTTPToken != "",
		OperatorKey: keyed, Login: cfg.Username != "", TLS: cfg.HTTPTLSCert != "",
		MaxDownload: cfg.MaxDownloadBytes, MaxBody: cfg.HTTPMaxBodyBytes,
		Timeout: cfg.Timeout, ActionTimeout: cfg.ActionTimeout, ElicitTimeout: cfg.ElicitationTimeout,
		KeyIdle: cfg.HTTPAPIKeyIdleTimeout, SessionIdle: cfg.HTTPSessionIdleTimeout, CacheTTL: cfg.HTTPAuthCacheTTL, Window: cfg.HTTPAuthFailureWindow,
		Drain:   cfg.HTTPDrainDelay,
		MaxKeys: cfg.HTTPMaxAPIKeys, MaxSessions: cfg.HTTPMaxSessions, MaxConcurrent: cfg.HTTPMaxConcurrentRequests,
		MaxFailures: cfg.HTTPAuthMaxFailures, Burst: cfg.HTTPRateLimitBurst, NetworkFactor: cfg.HTTPAuthNetworkFactor, RPS: cfg.HTTPRateLimitRPS,
		TrustedOrigins: cfg.HTTPTrustedOrigins, AllowedHosts: cfg.HTTPAllowedHosts, Proxies: cfg.HTTPTrustedProxies,
		ProxyHeader: cfg.HTTPTrustedProxyHeader, SocketMode: uint32(cfg.HTTPSocketMode),
		ServerCard: !cfg.DisableServerCard, CardRPS: cfg.HTTPDiscoveryRateLimitRPS, CardBurst: cfg.HTTPDiscoveryRateLimitBurst,
		Endpoint: cfg.HTTPEndpoint, ArcaneNetworks: cfg.HTTPArcaneNetworks, MaxKeysPerClient: cfg.HTTPMaxAPIKeysPerClient,
	}
	raw, err := json.Marshal(s)
	if err != nil {
		// Unreachable: the struct holds only JSON-encodable values.
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:6])
}
