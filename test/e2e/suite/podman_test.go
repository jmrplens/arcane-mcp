// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"strings"
	"testing"
)

// podmanBusybox is the image the Podman scenarios run; Podman pulls it from
// Docker Hub by its fully qualified name.
const podmanBusybox = "docker.io/library/busybox:1.37"

// TestPodman_Engine checks that a Docker environment refuses the pod routes.
// The Podman domains have scenarios of their own: podman (status, info,
// kube play / generate / down, auto-update) in podman_v3_test.go, pods in
// podman_pod_v3_test.go, quadlets in podman_quadlet_v3_test.go and secrets
// in podman_secret_v3_test.go.
func TestPodman_Engine(t *testing.T) {
	EachSurfaceWith(t, Options{Env: Podman}, func(t *T) {
		// Every other environment is Docker: the Podman routes refuse it.
		if msg := t.MustFail("podman_pod.list", map[string]any{"environmentId": "0"}, false); !strings.Contains(msg, "not detected") {
			t.Fatalf("podman_pod.list on the Docker environment = %q", msg)
		}
	})
}
