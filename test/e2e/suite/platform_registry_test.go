// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"fmt"
	"testing"
)

// The registry domain's scenarios are in registry_v3_test.go. This file
// keeps the in-estate registries they share with the image scenarios.

const (
	// platformRegistryImage is Docker's official registry image, pulled
	// from mirror.gcr.io (Docker Hub's official images without its pull
	// rate limit).
	platformRegistryImage = "mirror.gcr.io/library/registry"
	platformCraneImage    = "gcr.io/go-containerregistry/crane"
	platformRegistryUser  = "mcpe2e"
	platformRegistryPass  = "mcpe2e-registry-pass"
	// platformRegistryHtpasswd is platformRegistryUser:platformRegistryPass,
	// bcrypt (the only scheme registry:2 accepts), made with
	// `htpasswd -Bbn mcpe2e mcpe2e-registry-pass`.
	platformRegistryHtpasswd = "mcpe2e:$2y$05$tRHUbxUz4WjjVx5yjlnaHe2z5UVz2UJvcjE06208m3ck.vg2mTgwK"
)

// platformRegistries are the two registry:2 containers of the registry
// scenario, both published on the estate daemon:
//   - Plain: plain HTTP, anonymous, deletes enabled. Arcane browses it as an
//     insecure registry (repositories, tags, tag_delete).
//   - TLS: HTTPS with htpasswd auth and a throw-away CA that the daemon
//     trusts through /etc/docker/certs.d/<addr>/ca.crt. registry.test makes
//     the Docker daemon log in, and Docker logs in over plain HTTP only to
//     127.0.0.0/8, which Arcane (outside the daemon) cannot reach.
type platformRegistries struct {
	Plain, TLS string // host:port
}

func platformStartRegistries(t *testing.T) platformRegistries {
	t.Helper()
	st := platformSetup(t, Local)
	ip := platformDindIP(st)
	platformPull(st, platformRegistryImage, "2")
	platformPull(st, platformCraneImage, "debug")

	plain := platformContainer(st, map[string]any{
		"name": st.Name("registry"), "image": platformRegistryImage + ":2",
		"env":   []any{"REGISTRY_STORAGE_DELETE_ENABLED=true"},
		"ports": map[string]any{"5000": ""},
	})
	plainAddr := fmt.Sprintf("%s:%d", ip, platformPublicPort(st, plain, 5000))

	certs := platformNewTLS(st, ip)
	script := `mkdir -p /certs && printf '%s\n' "$CERT" > /certs/tls.crt && printf '%s\n' "$KEY" > /certs/tls.key && ` +
		`printf '%s\n' "$HTPASSWD" > /certs/htpasswd && exec registry serve /etc/docker/registry/config.yml`
	tls := platformContainer(st, map[string]any{
		"name": st.Name("registry-tls"), "image": platformRegistryImage + ":2",
		"entrypoint": []any{"sh", "-c", script},
		"env": []any{
			"CERT=" + certs.CertPEM, "KEY=" + certs.KeyPEM, "HTPASSWD=" + platformRegistryHtpasswd,
			"REGISTRY_HTTP_TLS_CERTIFICATE=/certs/tls.crt", "REGISTRY_HTTP_TLS_KEY=/certs/tls.key",
			"REGISTRY_AUTH=htpasswd", "REGISTRY_AUTH_HTPASSWD_REALM=mcpe2e", "REGISTRY_AUTH_HTPASSWD_PATH=/certs/htpasswd",
		},
		"ports": map[string]any{"5000": ""},
	})
	tlsAddr := fmt.Sprintf("%s:%d", ip, platformPublicPort(st, tls, 5000))

	// Make the daemon trust the CA for that address, and undo it afterwards.
	certsBind := []any{"/etc/docker/certs.d:/certsd"}
	platformRunToExit(st, st.Name("certsd-add"), map[string]any{
		"cmd":        []any{"sh", "-c", `mkdir -p "/certsd/$ADDR" && printf '%s' "$CA" > "/certsd/$ADDR/ca.crt"`},
		"env":        []any{"ADDR=" + tlsAddr, "CA=" + certs.CAPEM},
		"hostConfig": map[string]any{"binds": certsBind},
	})
	t.Cleanup(func() {
		params := map[string]any{
			"name": st.Name("certsd-rm"), "image": platformBusybox,
			"cmd": []any{"rm", "-rf", "/certsd/" + tlsAddr}, "hostConfig": map[string]any{"binds": certsBind},
			"labels": map[string]any{platformLabel: runID}, "autoRemove": true,
		}
		if res, err := st.caller.Call(st.Ctx(), "container.create", params, false); err != nil || res.IsError {
			t.Logf("could not remove certs.d/%s: %v %v", tlsAddr, err, res)
		}
	})

	// Seed the plain registry with one image the scenarios copy from.
	platformRunToExit(st, st.Name("crane-seed"), map[string]any{
		"image": platformCraneImage + ":debug",
		"cmd":   []any{"copy", "--insecure", "mirror.gcr.io/library/busybox:1.37", plainAddr + "/mcpe2e/base:1.37"},
	})
	return platformRegistries{Plain: plainAddr, TLS: tlsAddr}
}

// platformRegistryParams is a registry.create body for the estate registry
// user. On Arcane v3.2.1 no field of a create or update body is required:
// left out, enabled is true on create and every field keeps its stored
// value on update, while repositoryNames [] or null clears the list.
func platformRegistryParams(url, token, desc string, insecure bool) map[string]any {
	return map[string]any{
		"url": url, "username": platformRegistryUser, "token": token, "description": desc,
		"enabled": true, "insecure": insecure, "registryType": "generic", "repositoryNames": []any{},
	}
}
