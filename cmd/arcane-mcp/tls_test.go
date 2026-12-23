// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// certFileClock hands every writeTestCert call a later modification time.
var certFileClock atomic.Int64

// writeTestCert writes a self-signed P-256 certificate for cn and its key to
// dir/cert.pem and dir/key.pem. Each call stamps both files with a
// modification time later than any earlier call's: the file clock is coarse
// (the kernel's tick), so a rewrite within the same tick could keep the old
// time, and two certificates of the same size would then look unchanged to
// the reloader, which a real renewal never does.
func writeTestCert(t *testing.T, dir, cn string) (certFile, keyFile string) {
	t.Helper()
	certPEM, keyPEM := testCertPEM(t, cn, elliptic.P256())
	certFile, keyFile = filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	writeCertPair(t, certFile, keyFile, certPEM, keyPEM, time.Unix(1_600_000_000+certFileClock.Add(1), 0))
	return certFile, keyFile
}

// testCertPEM returns a self-signed certificate for cn on curve and its key,
// both PEM-encoded.
func testCertPEM(t *testing.T, cn string, curve elliptic.Curve) (certPEM, keyPEM []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(curve, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: cn},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), DNSNames: []string{cn},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	kder, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kder})
}

// writeCertPair writes a certificate and key and stamps both files with mtime.
func writeCertPair(t *testing.T, certFile, keyFile string, certPEM, keyPEM []byte, mtime time.Time) {
	t.Helper()
	for _, f := range []struct {
		name string
		data []byte
	}{{certFile, certPEM}, {keyFile, keyPEM}} {
		if err := os.WriteFile(f.name, f.data, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(f.name, mtime, mtime); err != nil {
			t.Fatal(err)
		}
	}
}

func subjectOf(t *testing.T, c *tls.Certificate) string {
	t.Helper()
	leaf, err := x509.ParseCertificate(c.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	return leaf.Subject.CommonName
}

func TestCertReloader_ReloadsChangesKeepsTheOldOnFailure(t *testing.T) {
	var logs bytes.Buffer
	setLogger(t, &logs)
	dir := t.TempDir()
	certFile, keyFile := writeTestCert(t, dir, "first.example")
	r, err := newCertReloader(certFile, keyFile)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_700_000_000, 0)
	r.now = func() time.Time { return now }
	get := func() string {
		t.Helper()
		c, gerr := r.GetCertificate(nil)
		if gerr != nil {
			t.Fatal(gerr)
		}
		return subjectOf(t, c)
	}
	if got := get(); got != "first.example" {
		t.Fatalf("served %q", got)
	}
	// A renewal is picked up, but not within the same second.
	writeTestCert(t, dir, "second.example")
	if got := get(); got != "first.example" {
		t.Fatalf("checked again within a second: %q", got)
	}
	now = now.Add(certCheckEvery)
	if got := get(); got != "second.example" || !strings.Contains(logs.String(), "reloaded the TLS certificate") {
		t.Fatalf("after the renewal: %q\n%s", got, logs.String())
	}
	// A half-written file keeps the certificate served, logged once.
	if err = os.WriteFile(certFile, []byte("garbage"), 0o600); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		now = now.Add(certCheckEvery)
		if got := get(); got != "second.example" {
			t.Fatalf("after a bad write: %q", got)
		}
	}
	if n := strings.Count(logs.String(), "cannot be loaded"); n != 1 {
		t.Fatalf("logged %d times:\n%s", n, logs.String())
	}
	// Files gone: the same.
	_ = os.Remove(certFile)
	now = now.Add(certCheckEvery)
	if got := get(); got != "second.example" || !strings.Contains(logs.String(), "cannot be read") {
		t.Fatalf("after removal: %q\n%s", got, logs.String())
	}
	// A good write is picked up again.
	writeTestCert(t, dir, "third.example")
	now = now.Add(certCheckEvery)
	if got := get(); got != "third.example" {
		t.Fatalf("after the fix: %q", got)
	}
}

// TestCertReloader_SizeOrTimeAloneIsAChange pins both halves of the stamp: a
// renewal with the old modification time but other sizes (as on a file
// system with one- or two-second timestamps), and one with the same sizes
// but a later time.
func TestCertReloader_SizeOrTimeAloneIsAChange(t *testing.T) {
	dir := t.TempDir()
	certFile, keyFile := writeTestCert(t, dir, "first.example")
	r, err := newCertReloader(certFile, keyFile)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_700_000_000, 0)
	r.now = func() time.Time { return now }
	served, err := os.Stat(certFile)
	if err != nil {
		t.Fatal(err)
	}
	mtime := served.ModTime()
	get := func() string {
		t.Helper()
		now = now.Add(certCheckEvery)
		c, gerr := r.GetCertificate(nil)
		if gerr != nil {
			t.Fatal(gerr)
		}
		return subjectOf(t, c)
	}

	// Same times, other sizes: a P-384 key is always longer than a P-256 one.
	bigCert, bigKey := testCertPEM(t, "bigger.example", elliptic.P384())
	writeCertPair(t, certFile, keyFile, bigCert, bigKey, mtime)
	if got := get(); got != "bigger.example" {
		t.Fatalf("other sizes, same times: served %q", got)
	}

	// Same sizes, a later time: a P-384 key has one length, and the
	// certificate's (its signature varies by a byte or two) is drawn again
	// until it matches.
	var sameCert, sameKey []byte
	for range 200 {
		sameCert, sameKey = testCertPEM(t, "second.example", elliptic.P384())
		if len(sameCert) == len(bigCert) && len(sameKey) == len(bigKey) {
			break
		}
	}
	if len(sameCert) != len(bigCert) || len(sameKey) != len(bigKey) {
		t.Fatal("no certificate of the same size in 200 draws")
	}
	writeCertPair(t, certFile, keyFile, sameCert, sameKey, mtime.Add(time.Second))
	if got := get(); got != "second.example" {
		t.Fatalf("same sizes, later time: served %q", got)
	}
}

func TestTLSConfigFor(t *testing.T) {
	if cfg, err := tlsConfigFor("", ""); cfg != nil || err != nil {
		t.Fatalf("no certificate: %v %v", cfg, err)
	}
	dir := t.TempDir()
	certFile, keyFile := writeTestCert(t, dir, "x.example")
	cfg, err := tlsConfigFor(certFile, keyFile)
	if err != nil || cfg.MinVersion != tls.VersionTLS12 || cfg.GetCertificate == nil {
		t.Fatalf("%+v %v", cfg, err)
	}
	if _, err = tlsConfigFor(certFile+".missing", keyFile); err == nil {
		t.Fatal("a missing certificate")
	}
	if _, err = tlsConfigFor(certFile, certFile); err == nil {
		t.Fatal("a key that is not one")
	}
}
