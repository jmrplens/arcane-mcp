// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"strings"

	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
)

// CredentialRule says whether a request the generic executor builds carries
// the operator's credential (ARCANE_API_KEY, or the session opened with
// ARCANE_USERNAME/ARCANE_PASSWORD).
type CredentialRule int

const (
	// OperatorCredential sends the configured API key or session, as for
	// every secured Arcane route.
	OperatorCredential CredentialRule = iota
	// ParameterCredential sends no operator credential: the route takes its
	// own credential as an X-API-Key header parameter (environment.pair,
	// notification.dispatch), an environment token rather than a user key.
	ParameterCredential
	// PublicRoute sends no operator credential: Arcane authenticates nobody
	// on the route (login, refresh, oidc.*, passkey logins, version, health,
	// app images, avatars), so the key would only travel for nothing, and
	// what authenticates the call, if anything, is in its parameters. On a
	// public route Arcane v2.16.1's middleware ignores X-API-Key and only
	// notes a valid bearer's user (backend/internal/auth/handler.go:667-677),
	// which no public handler but logout reads.
	PublicRoute
)

// CredentialFor is the credential rule of op, in this order:
//
//  1. a route with an X-API-Key header parameter uses that parameter as its
//     credential and never the operator's key, whether or not the caller
//     passed it (ParameterCredential);
//  2. a public route under /agents/{id}/ (settings.public) keeps the
//     operator's credential: Arcane's environment proxy authenticates the
//     caller before it forwards the request to a remote environment, so
//     without it every environment but the local one answers 401;
//  3. any other public route sends nothing (PublicRoute);
//  4. everything else sends the operator's credential.
//
// auth.logout is public too but has a handler of its own, which sends the
// session it ends.
func CredentialFor(op *openapi.Operation) CredentialRule {
	if op == nil {
		return OperatorCredential
	}
	for _, b := range op.Bindings {
		if b.In == openapi.InHeader && strings.EqualFold(b.Wire, "X-API-Key") {
			return ParameterCredential
		}
	}
	if op.Public && !strings.HasPrefix(op.Path, openapi.EnvironmentPathPrefix+"/") {
		return PublicRoute
	}
	return OperatorCredential
}

// credentialHeaders are the header parameters that carry a credential of
// the caller's own: an environment's API key (environment.pair,
// notification.dispatch) and an agent's enrollment and agent tokens
// (environment.enroll, Arcane v3's enroll-agent), lower case.
var credentialHeaders = map[string]bool{
	"x-api-key":                 true,
	"x-arcane-enrollment-token": true,
	"x-arcane-agent-token":      true,
}

// credentialParams names the properties of op that carry a credential of the
// caller's own, for the 401 hint of a route that does not send the
// operator's.
func credentialParams(op *openapi.Operation) []string {
	var out []string
	for _, b := range op.Bindings {
		if b.In == openapi.InHeader && credentialHeaders[strings.ToLower(b.Wire)] {
			out = append(out, b.Property)
		}
	}
	return out
}
