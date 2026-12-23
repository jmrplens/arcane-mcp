// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"crypto/tls"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"
)

// certCheckEvery bounds how often a handshake looks at the certificate
// files: a stat of two files, at most once a second over every connection.
const certCheckEvery = time.Second

// certReloader serves the TLS certificate of ARCANE_MCP_HTTP_TLS_CERT and
// _KEY, reloading it when either file changes (size or modification time),
// so a renewed certificate (certbot, cert-manager, a mounted secret) is
// picked up without a restart. No file watcher: a handshake checks the
// files' stamps, at most once per certCheckEvery. A change that cannot be
// loaded (half written, a key that does not match) keeps the certificate
// already served and is logged once per change; a later good write is
// picked up.
type certReloader struct {
	certFile, keyFile string
	now               func() time.Time

	mu       sync.Mutex
	cert     *tls.Certificate
	stamp    certStamp
	checked  time.Time
	failing  bool
	reported certStamp
}

// certStamp identifies the contents of the two files without reading them.
type certStamp struct {
	certSize, keySize int64
	certTime, keyTime int64
}

func stampOf(certFile, keyFile string) (certStamp, error) {
	ci, err := os.Stat(certFile) //nolint:gosec // G703: the operator's own ARCANE_MCP_HTTP_TLS_CERT/_KEY
	if err != nil {
		return certStamp{}, fmt.Errorf("stat certificate: %w", err)
	}
	ki, err := os.Stat(keyFile) //nolint:gosec // G703: the operator's own ARCANE_MCP_HTTP_TLS_CERT/_KEY
	if err != nil {
		return certStamp{}, fmt.Errorf("stat key: %w", err)
	}
	return certStamp{certSize: ci.Size(), keySize: ki.Size(), certTime: ci.ModTime().UnixNano(), keyTime: ki.ModTime().UnixNano()}, nil
}

// newCertReloader loads the pair; an error stops the server at startup
// (config already loaded it once, but the files may have gone since).
func newCertReloader(certFile, keyFile string) (*certReloader, error) {
	stamp, err := stampOf(certFile, keyFile)
	if err != nil {
		return nil, fmt.Errorf("TLS certificate: %w", err)
	}
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, fmt.Errorf("TLS certificate: %w", err)
	}
	return &certReloader{certFile: certFile, keyFile: keyFile, now: time.Now, cert: &cert, stamp: stamp}, nil
}

// GetCertificate implements tls.Config.GetCertificate.
func (r *certReloader) GetCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	if now.Sub(r.checked) < certCheckEvery {
		return r.cert, nil
	}
	r.checked = now
	stamp, err := stampOf(r.certFile, r.keyFile)
	if err != nil {
		r.reportOnce(certStamp{}, "the TLS certificate files cannot be read, so serving the certificate already loaded", err)
		return r.cert, nil
	}
	if stamp == r.stamp {
		return r.cert, nil
	}
	cert, err := tls.LoadX509KeyPair(r.certFile, r.keyFile)
	if err != nil {
		r.reportOnce(stamp, "the TLS certificate on disk cannot be loaded, so serving the previous one", err)
		return r.cert, nil
	}
	r.cert, r.stamp, r.failing = &cert, stamp, false
	slog.Info("reloaded the TLS certificate", "cert", r.certFile)
	return r.cert, nil
}

// reportOnce logs a failed reload once per state of the files.
func (r *certReloader) reportOnce(stamp certStamp, msg string, err error) {
	if r.failing && r.reported == stamp {
		return
	}
	r.failing, r.reported = true, stamp
	slog.Warn(msg, "cert", r.certFile, "key", r.keyFile, "error", err)
}

// tlsConfigFor returns the listener's TLS configuration, or nil without a
// certificate: TLS 1.2 at least, the certificate from the reloader.
func tlsConfigFor(certFile, keyFile string) (*tls.Config, error) {
	if certFile == "" {
		return nil, nil //nolint:nilnil // no certificate configured: plain HTTP, not a failure
	}
	r, err := newCertReloader(certFile, keyFile)
	if err != nil {
		return nil, err
	}
	return &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: r.GetCertificate}, nil
}
