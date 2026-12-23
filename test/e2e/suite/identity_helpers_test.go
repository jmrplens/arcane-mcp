// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

// Helpers of the identity group (auth, passkey, api_key, user, role, oidc,
// federated_credential, settings, notification, mobile_push, app_image,
// server): callers acting as another principal than the estate admin, a
// throw-away web server inside the estate (busybox httpd with CGI) that
// plays an OIDC provider, a webhook receiver or a push relay, ES256 JWTs,
// and a software WebAuthn authenticator.

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
	"github.com/jmrplens/arcane-mcp/v3/test/e2e/harness"
)

// identityPassword satisfies Arcane's default "strong" password policy
// (12+ characters, upper, lower, digit, symbol).
const identityPassword = "Mcp-E2e-Pass-2026!"

// identityAs returns a caller on t's surface that authenticates with opts
// (another user's session, or another API key: only APIKey, Username and
// Password are used) instead of the estate admin, through t's transport.
// Every request it sends Arcane carries a random X-Forwarded-For address
// (harness.RandomForwardedFor): in process through its HTTP client, and
// through a loopback harness.XFFProxy for the real binary, which gets the
// proxy as its ARCANE_URL. Calls are recorded in the ledger like any other.
func identityAs(t *T, opts arcane.Options) *T {
	t.Helper()
	mgr, err := estate.Manager(t.env.Manager)
	if err != nil {
		t.Fatal(err)
	}
	var c *surfacecall.Caller
	var audit *harness.AuditLog
	if launcher != nil {
		rc := remoteCaller(t.ctx, t.T, harness.ServerConfig{
			ArcaneURL: xffProxy(t, mgr.BaseURL), APIKey: opts.APIKey, Username: opts.Username, Password: opts.Password,
			EnvironmentID: t.envID, Surface: t.Surface, MaxDownloadBytes: 8 << 20, Timeout: 120 * time.Second,
		})
		c, audit = rc.Caller, rc.Audit()
	} else {
		c, audit = identityInProc(t, mgr.BaseURL, opts)
	}
	return &T{T: t.T, Surface: t.Surface, caller: c, audit: audit, env: t.env, envID: t.envID, ctx: t.ctx}
}

// identityInProc is identityAs's in-process server, whose Arcane client
// sends through identityXFF.
func identityInProc(t *T, baseURL string, opts arcane.Options) (*surfacecall.Caller, *harness.AuditLog) {
	t.Helper()
	opts.BaseURL = baseURL
	opts.Timeout = 120 * time.Second
	opts.UserAgent = "arcane-mcp-e2e-identity"
	opts.HTTPClient = &http.Client{Transport: identityXFF{http.DefaultTransport}}
	client, err := arcane.New(opts)
	if err != nil {
		t.Fatal(err)
	}
	deps := &toolutil.Deps{Client: client, EnvironmentID: t.envID, MaxDownloadBytes: 8 << 20}
	var policy toolutil.Policy
	audit := inProcAudit(&policy)
	c, err := surfacecall.Connect(t.ctx, t.Surface, catalog, deps, policy)
	if err != nil {
		t.Fatal(err)
	}
	t.T.Cleanup(func() { _ = c.Close() })
	return c, audit
}

// xffProxies holds one harness.XFFProxy per manager base URL, started on
// first use and stopped by closeXFFProxies after the run.
var xffProxies = struct {
	sync.Mutex
	m map[string]*harness.XFFProxy
}{m: map[string]*harness.XFFProxy{}}

// xffProxy returns the URL of the X-Forwarded-For proxy in front of base.
func xffProxy(t *T, base string) string {
	t.Helper()
	xffProxies.Lock()
	defer xffProxies.Unlock()
	p, ok := xffProxies.m[base]
	if !ok {
		var err error
		if p, err = harness.StartXFFProxy(base); err != nil {
			t.Fatal(err)
		}
		xffProxies.m[base] = p
	}
	return p.URL
}

// closeXFFProxies stops every proxy xffProxy started.
func closeXFFProxies() error {
	xffProxies.Lock()
	defer xffProxies.Unlock()
	var errs []error
	for base, p := range xffProxies.m {
		if err := p.Close(); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", base, err))
		}
		delete(xffProxies.m, base)
	}
	return errors.Join(errs...)
}

// identityXFF gives every request a random X-Forwarded-For address
// (harness.RandomForwardedFor), so Arcane's per-IP rate limit does not
// throttle the identity scenarios.
type identityXFF struct{ next http.RoundTripper }

func (x identityXFF) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("X-Forwarded-For", harness.RandomForwardedFor())
	return x.next.RoundTrip(r)
}

// identityAdmin is the estate admin (API key and session) through
// identityAs, so with a random X-Forwarded-For per request: use it for
// rate-limited public routes such as auth.login.
func identityAdmin(t *T) *T {
	t.Helper()
	mgr, err := estate.Manager(t.env.Manager)
	if err != nil {
		t.Fatal(err)
	}
	return identityAs(t, arcane.Options{APIKey: mgr.APIKey, Username: mgr.Username, Password: mgr.Password})
}

// identityCleanup is T.Cleanup for actions that are not destructive:
// T.Cleanup always passes confirm=true, which the individual surface rejects
// for tools without a confirm argument (settings.update, ...).
func identityCleanup(t *T, id string, params map[string]any) {
	t.T.Cleanup(func() {
		res, err := t.caller.Call(context.Background(), id, params, false)
		if err != nil || res.IsError {
			t.Logf("cleanup %s(%v) failed: %v %v", id, params, err, res)
			return
		}
		ledger.cleanup(t, id, t.Surface)
	})
}

// identityUser is a user created for one scenario.
type identityUser struct {
	ID       string
	Username string
	Password string
}

// identityNewUser creates a local user through the admin and deletes it at
// the end of the scenario.
func identityNewUser(t *T, label string) identityUser {
	t.Helper()
	name := t.Name(label)
	data := t.Must("user.create", map[string]any{
		"username": name, "password": identityPassword,
		"displayName": "E2E " + label, "email": name + "@example.com",
	})
	id := Str(data, "id")
	if id == "" || Str(data, "username") != name {
		t.Fatalf("user.create returned %v", data)
	}
	t.Cleanup("user.delete", map[string]any{"userId": id})
	return identityUser{ID: id, Username: name, Password: identityPassword}
}

// identitySession is a caller logged in as u with a session (no API key).
func identitySession(t *T, u identityUser) *T {
	return identityAs(t, arcane.Options{Username: u.Username, Password: u.Password})
}

// identityWeb is a busybox httpd running inside the estate's primary
// daemon, reachable from the managers at Base (http://docker:<port>).
// Executables under /www/cgi-bin run as CGI scripts.
type identityWeb struct {
	t    *T
	ID   string
	Port string
	Base string
}

// identityStartWeb starts the web server; hostPort "" picks a free port.
func identityStartWeb(t *T, label, hostPort string) *identityWeb {
	t.Helper()
	return identityStartHelper(t, label, hostPort, "mkdir -p /www/cgi-bin && exec httpd -f -p 8080 -h /www")
}

// The fake push relay is mobile_push_v3_test.go's.

func identityStartHelper(t *T, label, hostPort, script string) *identityWeb {
	t.Helper()
	pullTestImage(t)
	name := t.Name(label)
	created := t.Must("container.create", map[string]any{
		"name":   name,
		"image":  testImage,
		"cmd":    []any{"sh", "-c", script},
		"ports":  map[string]any{"8080": hostPort},
		"labels": map[string]any{"arcane-mcp-e2e": runID},
	})
	id := Str(created, "id")
	if id == "" {
		t.Fatalf("container.create returned no id: %v", created)
	}
	t.Cleanup("container.delete", map[string]any{"containerId": id, "force": true})
	t.Must("container.lifecycle", map[string]any{"action": "start", "containerId": id})
	w := &identityWeb{t: t, ID: id}
	t.Eventually(30*time.Second, "the web helper's published port", func() bool {
		list := t.Must("container.list", map[string]any{"search": name})
		it := FindItem(Items(list), "names", name)
		if it == nil {
			return false
		}
		ports, _ := it["ports"].([]any)
		for _, p := range ports {
			pm, _ := p.(map[string]any)
			if Str(pm, "privatePort") == "8080" && Str(pm, "publicPort") != "" && Str(pm, "publicPort") != "0" {
				w.Port = Str(pm, "publicPort")
				return true
			}
		}
		return false
	})
	w.Base = "http://docker:" + w.Port
	return w
}

// Exec runs a shell command in the helper and returns its output.
func (w *identityWeb) Exec(cmd string) string {
	w.t.Helper()
	out := w.t.Must("container.exec", map[string]any{"containerId": w.ID, "command": cmd})
	if code := Str(out, "exitCode"); code != "0" {
		w.t.Fatalf("helper exec %q exited %s: %v", cmd, code, out)
	}
	return Str(out, "output")
}

// Put writes a file (relative to /www); executable files become CGI scripts.
func (w *identityWeb) Put(path string, content []byte, executable bool) {
	w.t.Helper()
	b64 := base64.StdEncoding.EncodeToString(content)
	cmd := fmt.Sprintf("mkdir -p \"$(dirname /www/%[1]s)\" && echo %[2]s | base64 -d > /www/%[1]s", path, b64)
	if executable {
		cmd += " && chmod +x /www/" + path
	}
	w.Exec(cmd)
}

// PutJSON writes v as JSON.
func (w *identityWeb) PutJSON(path string, v any) {
	w.t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		w.t.Fatal(err)
	}
	w.Put(path, data, false)
}

// Read returns a file's content ("" when it does not exist).
func (w *identityWeb) Read(path string) string {
	w.t.Helper()
	out := w.t.Must("container.exec", map[string]any{"containerId": w.ID, "command": "cat /www/" + path + " 2>/dev/null; true"})
	return Str(out, "output")
}

// identityCGI is a CGI script that logs "<METHOD> <PATH_INFO> <body>" to
// /www/<log> and answers with the file /www/<reply> (or {} when missing)
// and the given status line.
func identityCGI(log, status, reply string) []byte {
	return []byte(`#!/bin/sh
body=$(head -c "${CONTENT_LENGTH:-0}")
printf '%s %s %s\n' "$REQUEST_METHOD" "$PATH_INFO" "$body" >> /www/` + log + `
printf 'Status: ` + status + `\r\nContent-Type: application/json\r\n\r\n'
if [ -f /www/` + reply + ` ]; then cat /www/` + reply + `; else printf '{}'; fi
`)
}

// identityKey is an ES256 signing key, used both as a JWT issuer key and as
// a WebAuthn credential.
type identityKey struct {
	priv *ecdsa.PrivateKey
	kid  string
}

func identityNewKey(tb testing.TB) *identityKey {
	tb.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		tb.Fatal(err)
	}
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return &identityKey{priv: priv, kid: fmt.Sprintf("e2e-%x", b)}
}

func (k *identityKey) xy() (x, y []byte) {
	raw, err := k.priv.PublicKey.Bytes() // 0x04 || X || Y
	if err != nil {
		panic(err)
	}
	return raw[1:33], raw[33:65]
}

// JWKS returns the public key set.
func (k *identityKey) JWKS() map[string]any {
	x, y := k.xy()
	return map[string]any{"keys": []any{map[string]any{
		"kty": "EC", "crv": "P-256", "alg": "ES256", "use": "sig", "kid": k.kid,
		"x": base64.RawURLEncoding.EncodeToString(x), "y": base64.RawURLEncoding.EncodeToString(y),
	}}}
}

// JWT signs claims (ES256).
func (k *identityKey) JWT(tb testing.TB, claims map[string]any) string {
	tb.Helper()
	head, err := json.Marshal(map[string]any{"alg": "ES256", "typ": "JWT", "kid": k.kid})
	if err != nil {
		tb.Fatal(err)
	}
	body, err := json.Marshal(claims)
	if err != nil {
		tb.Fatal(err)
	}
	input := base64.RawURLEncoding.EncodeToString(head) + "." + base64.RawURLEncoding.EncodeToString(body)
	sum := sha256.Sum256([]byte(input))
	r, s, err := ecdsa.Sign(rand.Reader, k.priv, sum[:])
	if err != nil {
		tb.Fatal(err)
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return input + "." + base64.RawURLEncoding.EncodeToString(sig)
}

// identityAuthenticator is a software WebAuthn authenticator holding one
// discoverable ES256 credential ("none" attestation, user verification).
type identityAuthenticator struct {
	key    *identityKey
	credID []byte
	userID []byte
	rpID   string
	origin string
	count  uint32
}

// identityNewAuthenticator builds an authenticator for t's manager: the RP
// ID and origin derive from the manager's APP_URL (http://localhost:<port>).
func identityNewAuthenticator(t *T) *identityAuthenticator {
	t.Helper()
	mgr, err := estate.Manager(t.env.Manager)
	if err != nil {
		t.Fatal(err)
	}
	port := mgr.BaseURL[strings.LastIndex(mgr.BaseURL, ":")+1:]
	id := make([]byte, 32)
	_, _ = rand.Read(id)
	return &identityAuthenticator{key: identityNewKey(t.T), credID: id, rpID: "localhost", origin: "http://localhost:" + port}
}

// identityPublicKey extracts options.publicKey from a begin response, whose
// options may or may not be wrapped in {"publicKey": ...}.
func identityPublicKey(t *T, options any) map[string]any {
	t.Helper()
	o, _ := options.(map[string]any)
	if pk, ok := o["publicKey"].(map[string]any); ok {
		return pk
	}
	if o == nil || o["challenge"] == nil {
		t.Fatalf("no WebAuthn options in %v", options)
	}
	return o
}

func (a *identityAuthenticator) clientData(t *T, typ, challenge string) []byte {
	t.Helper()
	cd, err := json.Marshal(map[string]any{"type": typ, "challenge": challenge, "origin": a.origin, "crossOrigin": false})
	if err != nil {
		t.Fatal(err)
	}
	return cd
}

func (a *identityAuthenticator) authData(attested bool) []byte {
	rp := sha256.Sum256([]byte(a.rpID))
	out := append([]byte{}, rp[:]...)
	flags := byte(0x01 | 0x04) // user present, user verified
	if attested {
		flags |= 0x40
	}
	a.count++
	out = append(out, flags)
	out = binary.BigEndian.AppendUint32(out, a.count)
	if attested {
		out = append(out, make([]byte, 16)...) // AAGUID
		out = binary.BigEndian.AppendUint16(out, uint16(len(a.credID)))
		out = append(out, a.credID...)
		x, y := a.key.xy()
		// COSE_Key {1: 2 (EC2), 3: -7 (ES256), -1: 1 (P-256), -2: x, -3: y}
		cose := []byte{0xa5, 0x01, 0x02, 0x03, 0x26, 0x20, 0x01, 0x21, 0x58, 0x20}
		cose = append(cose, x...)
		cose = append(cose, 0x22, 0x58, 0x20)
		cose = append(cose, y...)
		out = append(out, cose...)
	}
	return out
}

func cborText(s string) []byte { return append([]byte{0x60 | byte(len(s))}, s...) }

func cborBytes(b []byte) []byte {
	switch {
	case len(b) < 24:
		return append([]byte{0x40 | byte(len(b))}, b...)
	case len(b) < 256:
		return append([]byte{0x58, byte(len(b))}, b...)
	default:
		return append(binary.BigEndian.AppendUint16([]byte{0x59}, uint16(len(b))), b...)
	}
}

var b64u = base64.RawURLEncoding

// Register answers a registration begin response (passkeyBeginResponse).
func (a *identityAuthenticator) Register(t *T, begin map[string]any) map[string]any {
	t.Helper()
	pk := identityPublicKey(t, begin["options"])
	if rp := Str(pk, "rp.id"); rp != "" && rp != a.rpID {
		t.Fatalf("registration RP ID = %q, authenticator expects %q", rp, a.rpID)
	}
	uid, err := b64u.DecodeString(strings.TrimRight(Str(pk, "user.id"), "="))
	if err != nil || len(uid) == 0 {
		t.Fatalf("registration options carry no user.id: %v", pk)
	}
	a.userID = uid
	att := []byte{0xa3}
	att = append(att, cborText("fmt")...)
	att = append(att, cborText("none")...)
	att = append(att, cborText("attStmt")...)
	att = append(att, 0xa0)
	att = append(att, cborText("authData")...)
	att = append(att, cborBytes(a.authData(true))...)
	return map[string]any{
		"id": b64u.EncodeToString(a.credID), "rawId": b64u.EncodeToString(a.credID), "type": "public-key",
		"authenticatorAttachment": "platform", "clientExtensionResults": map[string]any{},
		"response": map[string]any{
			"clientDataJSON":    b64u.EncodeToString(a.clientData(t, "webauthn.create", Str(pk, "challenge"))),
			"attestationObject": b64u.EncodeToString(att),
			"transports":        []any{"internal"},
		},
	}
}

// Assert answers assertion options (the "options" of a begin response or of
// an MFA challenge).
func (a *identityAuthenticator) Assert(t *T, options any) map[string]any {
	t.Helper()
	pk := identityPublicKey(t, options)
	cd := a.clientData(t, "webauthn.get", Str(pk, "challenge"))
	ad := a.authData(false)
	sum := sha256.Sum256(cd)
	digest := sha256.Sum256(append(append([]byte{}, ad...), sum[:]...))
	sig, err := ecdsa.SignASN1(rand.Reader, a.key.priv, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return map[string]any{
		"id": b64u.EncodeToString(a.credID), "rawId": b64u.EncodeToString(a.credID), "type": "public-key",
		"authenticatorAttachment": "platform", "clientExtensionResults": map[string]any{},
		"response": map[string]any{
			"clientDataJSON":    b64u.EncodeToString(cd),
			"authenticatorData": b64u.EncodeToString(ad),
			"signature":         b64u.EncodeToString(sig),
			"userHandle":        b64u.EncodeToString(a.userID),
		},
	}
}
