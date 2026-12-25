// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil_test

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// publicOperations is every operation of the vendored spec on which Arcane
// authenticates nobody, with the credential rule decided for it. A new public
// route in a spec update fails TestCredentialFor_EveryPublicOperationDecided
// until it is added here, deliberately.
var publicOperations = map[string]toolutil.CredentialRule{
	// App images and avatars: static assets.
	"get-favicon":         toolutil.PublicRoute,
	"get-logo":            toolutil.PublicRoute,
	"get-default-profile": toolutil.PublicRoute,
	"get-pwa-icon":        toolutil.PublicRoute,
	"getUserAvatar":       toolutil.PublicRoute,
	// Version and health.
	"getAppVersion": toolutil.PublicRoute,
	"getVersion":    toolutil.PublicRoute,
	"health-check":  toolutil.PublicRoute,
	// The HEAD twin of health-check, allowlisted (no action): were it served,
	// it would go out as health-check does.
	"health-check-head": toolutil.PublicRoute,
	// The readiness probe, an operation of the document since v3.
	"health-ready": toolutil.PublicRoute,
	// Logins: the credential is in the body (password, refresh token, code,
	// passkey assertion, MFA challenge).
	"login":                          toolutil.PublicRoute,
	"refresh-token":                  toolutil.PublicRoute,
	"logout":                         toolutil.PublicRoute, // auth.logout's handler sends its session itself
	"begin-passkey-mfa":              toolutil.PublicRoute,
	"finish-passkey-mfa":             toolutil.PublicRoute,
	"use-passkey-recovery-code":      toolutil.PublicRoute,
	"get-passkey-login-availability": toolutil.PublicRoute,
	"begin-passkey-login":            toolutil.PublicRoute,
	"finish-passkey-login":           toolutil.PublicRoute,
	"exchange-mobile-passkey-login":  toolutil.PublicRoute,
	"finish-mobile-passkey-login":    toolutil.PublicRoute,
	"handle-oidc-callback":           toolutil.PublicRoute,
	"get-oidc-config":                toolutil.PublicRoute,
	"initiate-oidc-device-auth":      toolutil.PublicRoute,
	"exchange-oidc-device-token":     toolutil.PublicRoute,
	"get-oidc-status":                toolutil.PublicRoute,
	"get-oidc-auth-url":              toolutil.PublicRoute,
	// The enrollment token header is the credential (environment.enroll):
	// the operator's key would travel for nothing, and a 401 is about the
	// token the caller passed, which the public-route hint says.
	"enroll-agent": toolutil.PublicRoute,
	// The SCIM 2.0 protocol (Arcane v3.5.0), allowlisted (no action): Arcane
	// takes only the SCIM token there and refuses every user credential, so
	// were one served, the operator's key would travel for nothing.
	"scim-get-service-provider-config": toolutil.PublicRoute,
	"scim-list-resource-types":         toolutil.PublicRoute,
	"scim-get-resource-type":           toolutil.PublicRoute,
	"scim-list-schemas":                toolutil.PublicRoute,
	"scim-get-schema":                  toolutil.PublicRoute,
	"scim-list-users":                  toolutil.PublicRoute,
	"scim-search-users":                toolutil.PublicRoute,
	"scim-search":                      toolutil.PublicRoute,
	"scim-create-user":                 toolutil.PublicRoute,
	"scim-get-user":                    toolutil.PublicRoute,
	"scim-replace-user":                toolutil.PublicRoute,
	"scim-patch-user":                  toolutil.PublicRoute,
	"scim-delete-user":                 toolutil.PublicRoute,
	"scim-list-groups":                 toolutil.PublicRoute,
	"scim-create-group":                toolutil.PublicRoute,
	"scim-get-group":                   toolutil.PublicRoute,
	"scim-replace-group":               toolutil.PublicRoute,
	"scim-patch-group":                 toolutil.PublicRoute,
	"scim-delete-group":                toolutil.PublicRoute,
	// The X-API-Key parameter is the credential.
	"pairEnvironment": toolutil.ParameterCredential,
	// Proxied to remote environments, which Arcane does only for an
	// authenticated caller.
	"get-public-settings": toolutil.OperatorCredential,
}

func TestCredentialFor_EveryPublicOperationDecided(t *testing.T) {
	specDoc, err := vendoredSpec()
	if err != nil {
		t.Fatal(err)
	}
	var public []string
	for _, op := range specDoc.Operations() {
		if op.Public {
			public = append(public, op.ID)
		}
	}
	var want []string
	for id := range publicOperations {
		want = append(want, id)
	}
	slices.Sort(public)
	slices.Sort(want)
	if !slices.Equal(public, want) {
		t.Fatalf("public operations of the vendored spec = %v\nwant (decided in publicOperations) %v", public, want)
	}
	for id, rule := range publicOperations {
		op, _ := specDoc.Operation(id)
		if got := toolutil.CredentialFor(op); got != rule {
			t.Errorf("CredentialFor(%s) = %d, want %d", id, got, rule)
		}
	}
}

func TestCredentialFor_Rules(t *testing.T) {
	tests := []struct {
		name string
		op   *openapi.Operation
		want toolutil.CredentialRule
	}{
		{"no operation", nil, toolutil.OperatorCredential},
		{"secured", &openapi.Operation{Path: "/containers"}, toolutil.OperatorCredential},
		{"public", &openapi.Operation{Path: "/health", Public: true}, toolutil.PublicRoute},
		{"public under an environment", &openapi.Operation{Path: "/agents/{id}/settings/public", Public: true}, toolutil.OperatorCredential},
		{"public environment CRUD path is not a sub-resource", &openapi.Operation{Path: "/agents/{id}", Public: true}, toolutil.PublicRoute},
		{"X-API-Key parameter on a secured route", &openapi.Operation{Path: "/x", Bindings: []openapi.Binding{{Property: "apiKey", In: openapi.InHeader, Wire: "X-API-Key"}}}, toolutil.ParameterCredential},
		{"x-api-key parameter, any case, on a public route", &openapi.Operation{Path: "/x", Public: true, Bindings: []openapi.Binding{{Property: "apiKey", In: openapi.InHeader, Wire: "x-api-key"}}}, toolutil.ParameterCredential},
		{"another header", &openapi.Operation{Path: "/x", Bindings: []openapi.Binding{{Property: "stepUpToken", In: openapi.InHeader, Wire: "X-Step-Up-Token"}}}, toolutil.OperatorCredential},
		{"apiKey in the query is no credential header", &openapi.Operation{Path: "/x", Bindings: []openapi.Binding{{Property: "X-API-Key", In: openapi.InQuery, Wire: "X-API-Key"}}}, toolutil.OperatorCredential},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := toolutil.CredentialFor(tt.op); got != tt.want {
				t.Fatalf("CredentialFor = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestBuildRequest_CredentialPerRoute(t *testing.T) {
	tests := []struct {
		op            string
		args          map[string]any
		wantAnonymous bool
	}{
		{"login", map[string]any{"username": "u", "password": "p"}, true},
		{"refresh-token", map[string]any{"refreshToken": "r"}, true},
		{"health-check", nil, true},
		{"getVersion", nil, true},
		{"get-oidc-status", nil, true},
		{"begin-passkey-login", nil, true},
		{"getUserAvatar", map[string]any{"userId": "u1"}, true},
		{"pairEnvironment", map[string]any{"apiKey": "arc_x"}, true},
		{"get-public-settings", map[string]any{}, false},
		{"list-containers", map[string]any{}, false},
		// No security of their own: they inherit the document's requirement.
		{"listTemplatesPaginated", nil, false},
		{"list-system-backups", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.op, func(t *testing.T) {
			args := tt.args
			if args == nil {
				args = map[string]any{}
			}
			req, err := toolutil.BuildRequest(&toolutil.Deps{EnvironmentID: "e1"}, opSpec(t, tt.op), args)
			if err != nil {
				t.Fatalf("BuildRequest: %v", err)
			}
			if req.Anonymous != tt.wantAnonymous {
				t.Fatalf("Anonymous = %v, want %v", req.Anonymous, tt.wantAnonymous)
			}
		})
	}
}

// TestExecuteREST_PublicRoute_NoOperatorKey checks the wire: a public route
// reaches Arcane without the configured X-API-Key, a secured one with it.
func TestExecuteREST_PublicRoute_NoOperatorKey(t *testing.T) {
	srv, deps := newArcaneServer(t, jsonHandler(http.StatusOK, `{"success":true,"data":{"status":"UP"}}`))
	for _, tc := range []struct {
		op      string
		wantKey string
	}{{"health-check", ""}, {"list-containers", "k"}} {
		if _, err := toolutil.ExecuteREST(context.Background(), deps, opSpec(t, tc.op), map[string]any{}); err != nil {
			t.Fatalf("%s: %v", tc.op, err)
		}
		srv.mu.Lock()
		got, auth := srv.last.Header.Get("X-API-Key"), srv.last.Header.Get("Authorization")
		srv.mu.Unlock()
		if got != tc.wantKey || auth != "" {
			t.Errorf("%s sent X-API-Key %q and Authorization %q, want key %q", tc.op, got, auth, tc.wantKey)
		}
	}
}

func TestDescribeError_Unauthorized_NamesTheCredentialSent(t *testing.T) {
	handler := func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
		return nil, errors.New("unused")
	}
	logout := opSpec(t, "logout")
	logout.Handler = handler
	tests := []struct {
		name    string
		spec    *toolutil.ActionSpec
		want    string
		notWant string
	}{
		{"environment.pair", opSpec(t, "pairEnvironment"), "refused the apiKey parameter", "Check ARCANE_API_KEY"},
		{"notification.dispatch", opSpec(t, "dispatch-notification"), "refused the apiKey parameter", "Check ARCANE_API_KEY"},
		{"environment.enroll names its token headers", opSpec(t, "enroll-agent"), "Arcane refused the arcaneEnrollmentToken, arcaneAgentToken parameter (missing, not valid or used up)", "Check ARCANE_API_KEY"},
		{"auth.login", opSpec(t, "login"), "Arcane rejected the credentials passed in its parameters", "Check ARCANE_API_KEY"},
		{"auth.refresh", opSpec(t, "refresh-token"), "does not send the server's credentials", "Check ARCANE_API_KEY"},
		{"auth.logout keeps its handler's session", logout, "Check ARCANE_API_KEY", "does not send"},
		{"settings.public sends the operator's key", opSpec(t, "get-public-settings"), "Check ARCANE_API_KEY", "does not send"},
		{"secured route", opSpec(t, "list-containers"), "Check ARCANE_API_KEY", "parameter"},
		{"handler without operation", &toolutil.ActionSpec{ID: "a.b", Domain: "a", Handler: handler}, "Check ARCANE_API_KEY", "parameter"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := toolutil.DescribeError(tt.spec, &arcane.APIError{Status: http.StatusUnauthorized}, nil)
			if !strings.Contains(got, tt.want) || strings.Contains(got, tt.notWant) {
				t.Fatalf("DescribeError = %q, want %q and not %q", got, tt.want, tt.notWant)
			}
		})
	}
}
