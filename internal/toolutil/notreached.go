// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
)

// The troubleshooting page's sections the hints link to (wiring.WebsiteURL's
// operations/troubleshooting/). Each is written out whole so that
// test/sitelinks finds it in this file and checks that the section exists.
const (
	notReachedDoc  = "https://docs.jmrp.io/arcane-mcp/operations/troubleshooting/#arcane-cannot-be-reached"
	certificateDoc = "https://docs.jmrp.io/arcane-mcp/operations/troubleshooting/#certificate-errors"
)

// notReached is why a request never reached Arcane, by the error the HTTP
// client returned (notReachedOf).
type notReached int

const (
	// reachedOrUnknown: the request may have reached Arcane (a connection
	// closed during the exchange, a timeout awaiting the answer), or the
	// error is not the transport's.
	reachedOrUnknown notReached = iota
	// proxyFailed: the HTTP proxy of HTTPS_PROXY or HTTP_PROXY could not be
	// reached (net/http's "proxyconnect" error).
	proxyFailed
	// nameFailed: the URL's host name did not resolve.
	nameFailed
	// dialFailed: the connection to Arcane's address was refused or timed
	// out, or the network is unreachable.
	dialFailed
	// certRefused: Arcane's TLS certificate did not verify.
	certRefused
	// plainHTTP: an https URL whose port answers plain HTTP.
	plainHTTP
)

// notReachedOf tells, by type, an error of the HTTP client that kept the
// request from reaching Arcane at all: no connection, or no TLS session.
// Nothing about Arcane's own answers counts (those are APIErrors), and a
// cancelled call is not classified: the caller went away.
func notReachedOf(err error) notReached {
	if errors.Is(err, context.Canceled) {
		return reachedOrUnknown
	}
	op, isOp := errors.AsType[*net.OpError](err)
	if isOp && op.Op == "proxyconnect" {
		return proxyFailed
	}
	if _, ok := errors.AsType[*net.DNSError](err); ok {
		return nameFailed
	}
	if isOp && op.Op == "dial" {
		return dialFailed
	}
	if _, ok := errors.AsType[*tls.CertificateVerificationError](err); ok {
		return certRefused
	}
	if errors.Is(err, http.ErrSchemeMismatch) {
		return plainHTTP
	}
	return reachedOrUnknown
}

// notReachedHint is the next step when a request never reached Arcane
// (notReachedOf), or "" when it may have. The URL it names is ARCANE_URL,
// or, in HTTP endpoint mode (D56), the one the client sent.
func notReachedHint(err error, source CredentialSource) string {
	url := "ARCANE_URL"
	if source == CredentialClientEndpoint {
		url = "the Arcane URL this client sent (X-Arcane-URL)"
	}
	doc := notReachedDoc
	var what string
	switch notReachedOf(err) {
	case proxyFailed:
		what = "the server could not connect to the HTTP proxy it was told to use (HTTPS_PROXY or HTTP_PROXY), so the request never reached Arcane. Fix the proxy setting, or put Arcane's host in NO_PROXY."
	case nameFailed:
		what = "the host name of " + url + " does not resolve from where this server runs, so the request never reached Arcane. Check the name (in a container, use the Arcane service's name on a shared network, or the host's name)."
	case dialFailed:
		what = "the server could not connect to Arcane, so the request never reached it. Check that " + url + " has the scheme, host and port Arcane listens on, as seen from where this server runs (in a container, localhost is the container itself), and that Arcane is running."
	case certRefused:
		what = "Arcane's TLS certificate was not accepted (signed by an authority this server does not trust, or issued for another name), so the request was not sent. Trust the authority, or use the name the certificate was issued for in " + url + "."
		doc = certificateDoc
	case plainHTTP:
		what = url + " is https, but Arcane answers plain HTTP on that port, so the request was not sent. Use http:// in it, or serve Arcane over TLS."
	default:
		return ""
	}
	return "\nHint: " + what + " See " + doc
}
