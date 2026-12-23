// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	e2eledger "github.com/jmrplens/arcane-mcp/v3/cmd/audit_e2e_coverage/ledger"
	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
)

// Helpers of the platform group (platform_*_test.go): environments, jobs,
// diagnostics, webhooks, uploads, registries, S3 destinations and backups.
// Everything is prefixed "platform" so it never collides with other groups.

const (
	platformBusybox = "busybox:1.37"
	// platformLabel marks every helper container of this group.
	platformLabel = "arcane-mcp-e2e-platform"
)

// platformSetup returns a scenario-independent caller on the parent test,
// for shared fixtures (helper containers) that outlive one surface. Its
// calls go through the dynamic surface and are recorded like any other.
func platformSetup(t *testing.T, env Env) *T {
	t.Helper()
	st := newT(t, "dynamic", Options{Env: env})
	st.Surface = "setup" // Name() → mcpe2e-<run>-set-<label>
	return st
}

// platformCall is Call without the ledger's surface being "setup": fixture
// calls are recorded under the dynamic surface they really went through.
func (t *T) platformMust(id string, params map[string]any) map[string]any {
	t.Helper()
	res := t.platformAttempt(id, params)
	if res.IsError {
		t.Fatalf("%s(%v) failed: %s", id, params, res.Text)
	}
	return res.Data
}

// platformAttempt is platformMust that leaves a failure for the caller to
// judge, as Attempt does.
func (t *T) platformAttempt(id string, params map[string]any) *surfacecall.Result {
	t.Helper()
	mark := t.audit.Mark()
	res, err := t.caller.Call(t.ctx, id, params, platformConfirm(id))
	if err != nil {
		t.Fatalf("%s: protocol error: %v", id, err)
	}
	ledger.must(t, id, t.caller.Surface, res)
	t.confirm(id, t.caller.Surface, e2eledger.KindMust, mark, !res.IsError)
	return res
}

// platformConfirm reports whether id is destructive (and so takes confirm).
func platformConfirm(id string) bool {
	if spec, ok := catalog.Lookup(id); ok {
		return spec.Destructive
	}
	return false
}

// platformCleanup registers a best-effort call at the end of the scenario,
// passing confirm only to destructive actions (the individual surface
// rejects an unknown confirm argument), and logs failures.
func platformCleanup(t *T, id string, params map[string]any) {
	t.T.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		res, err := t.caller.Call(ctx, id, params, platformConfirm(id))
		if err == nil && !res.IsError {
			ledger.cleanup(t, id, t.caller.Surface)
			return
		}
		var msg string
		if err != nil {
			msg = err.Error()
		} else {
			msg = res.Text
		}
		if !strings.Contains(msg, "404") && !strings.Contains(msg, "not found") && !strings.Contains(msg, "No such") { // already gone: the scenario removed it itself
			t.Logf("cleanup %s(%v) failed: %s", id, params, msg)
		}
	})
}

// platformNum reads a numeric field by dotted path.
func platformNum(data map[string]any, path string) float64 {
	f, _ := strconv.ParseFloat(Str(data, path), 64)
	return f
}

// platformList returns data[key] as a slice of objects.
func platformList(data map[string]any, key string) []map[string]any {
	raw, _ := data[key].([]any)
	out := make([]map[string]any, 0, len(raw))
	for _, r := range raw {
		if m, ok := r.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// platformBlob runs a download action and returns its content (the embedded
// binary resource, or the inline text of a text download) and metadata.
func platformBlob(t *T, id string, params map[string]any) (content []byte, data map[string]any) {
	t.Helper()
	res := t.MustResult(id, params, false)
	for _, c := range res.Raw.Content {
		if er, ok := c.(*mcp.EmbeddedResource); ok && er.Resource != nil && len(er.Resource.Blob) > 0 {
			return er.Resource.Blob, res.Data
		}
	}
	// Text downloads come back inline.
	if s, ok := res.Data["content"].(string); ok && s != "" {
		return []byte(s), res.Data
	}
	t.Fatalf("%s returned no embedded binary resource or text content: %v", id, res.Data)
	return nil, nil
}

var platformPulled sync.Map // env manager/role + image → done

// platformPull pulls an image once per process and daemon, retrying a
// registry's rate limit or a dropped connection (pullRetrying).
func platformPull(t *T, image, tag string) {
	t.Helper()
	key := t.env.Manager + "/" + t.env.Role + "/" + image + ":" + tag
	if _, ok := platformPulled.Load(key); ok {
		return
	}
	params := map[string]any{"imageName": image, "tag": tag}
	res := pullRetrying(t, image+":"+tag, pullWait, func() *surfacecall.Result { return t.platformAttempt("image.pull", params) })
	if res.IsError {
		t.Fatalf("image.pull(%v) failed: %s", params, res.Text)
	}
	if s := Str(res.Data, "status"); s != "completed" {
		t.Fatalf("image.pull %s:%s status = %q: %v", image, tag, s, res.Data)
	}
	platformPulled.Store(key, true)
}

// platformContainer creates and starts a labeled helper container,
// removes it at the end of the test, and returns its ID.
func platformContainer(t *T, params map[string]any) string {
	t.Helper()
	labels, _ := params["labels"].(map[string]any)
	if labels == nil {
		labels = map[string]any{}
	}
	labels[platformLabel] = runID
	params["labels"] = labels
	created := t.platformMust("container.create", params)
	id := Str(created, "id")
	if id == "" {
		t.Fatalf("container.create returned no id: %v", created)
	}
	platformCleanup(t, "container.delete", map[string]any{"containerId": id, "force": true})
	return id
}

// platformPublicPort waits for the host port a container's private port is
// published on.
func platformPublicPort(t *T, id string, private int) int {
	t.Helper()
	var port int
	t.Eventually(30*time.Second, "a published port", func() bool {
		got := t.platformMust("container.get", map[string]any{"containerId": id})
		for _, p := range platformList(got, "ports") {
			if int(platformNum(p, "privatePort")) == private && platformNum(p, "publicPort") > 0 {
				port = int(platformNum(p, "publicPort"))
				return true
			}
		}
		return false
	})
	return port
}

// platformRunToExit runs a one-shot busybox container to completion and
// returns its output.
func platformRunToExit(t *T, name string, params map[string]any) string {
	t.Helper()
	params["name"] = name
	if params["image"] == nil {
		params["image"] = platformBusybox
	}
	id := platformContainer(t, params)
	t.Eventually(60*time.Second, name+" to exit", func() bool {
		got := t.platformMust("container.get", map[string]any{"containerId": id})
		return Str(got, "state.status") == "exited" || Str(got, "state.running") == "false"
	})
	got := t.platformMust("container.get", map[string]any{"containerId": id})
	if code := Str(got, "state.exitCode"); code != "0" {
		logs := t.platformMust("container.logs", map[string]any{"containerId": id, "tail": "50"})
		t.Fatalf("%s exited with %s: %v", name, code, logs)
	}
	logs := t.platformMust("container.logs", map[string]any{"containerId": id, "tail": "200"})
	return Str(logs, "lines")
}

var (
	platformDindOnce sync.Once
	platformDindAddr string
	platformDindErr  string
)

var platformIPRe = regexp.MustCompile(`inet (\d+\.\d+\.\d+\.\d+)/`)

// platformDindIP returns the estate daemon's address on the compose
// network. Both Arcane (outside the daemon) and the helper containers
// Arcane starts inside it (backup tools) reach a published port there; the
// compose name "docker" resolves only from outside, 127.0.0.1 only inside.
// It is discovered through Arcane itself: a host-network busybox prints the
// daemon's eth0 address.
func platformDindIP(t *T) string {
	t.Helper()
	platformDindOnce.Do(func() {
		platformPull(t, "busybox", "1.37")
		out := platformRunToExit(t, t.Name("dind-ip"), map[string]any{
			"cmd":        []any{"ip", "-4", "-o", "addr", "show", "eth0"},
			"hostConfig": map[string]any{"networkMode": "host"},
		})
		m := platformIPRe.FindStringSubmatch(out)
		if m == nil {
			platformDindErr = "no eth0 address in: " + out
			return
		}
		platformDindAddr = m[1]
	})
	if platformDindAddr == "" {
		t.Fatalf("platformDindIP: %s", platformDindErr)
	}
	return platformDindAddr
}

// platformTLS is a throw-away CA and a server certificate for one IP.
type platformTLS struct {
	CAPEM, CertPEM, KeyPEM string
}

func platformNewTLS(t *T, ip string) platformTLS {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	caTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "mcpe2e-platform-ca"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	srvKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	srvTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: ip},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(24 * time.Hour),
		IPAddresses: []net.IP{net.ParseIP(ip)},
		KeyUsage:    x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	srvDER, err := x509.CreateCertificate(rand.Reader, srvTmpl, caTmpl, &srvKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(srvKey)
	if err != nil {
		t.Fatal(err)
	}
	enc := func(typ string, der []byte) string {
		return string(pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: der}))
	}
	return platformTLS{CAPEM: enc("CERTIFICATE", caDER), CertPEM: enc("CERTIFICATE", srvDER), KeyPEM: enc("EC PRIVATE KEY", keyDER)}
}

// platformContains reports whether s contains every one of subs.
func platformContains(s string, subs ...string) bool {
	for _, sub := range subs {
		if !strings.Contains(s, sub) {
			return false
		}
	}
	return true
}
