// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package harness

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
)

// dockerHelperEnv makes TestDockerHelperProcess act as the docker CLI: its
// value is what it prints, and "fail:" makes it fail with that on stderr.
const dockerHelperEnv = "ARCANE_E2E_TEST_DOCKER_HELPER"

// TestDockerHelperProcess is not a test: DockerHost runs the test binary as
// its docker CLI, and this answers in its place.
func TestDockerHelperProcess(t *testing.T) {
	out, ok := os.LookupEnv(dockerHelperEnv)
	if !ok {
		t.Skip("helper process for TestDockerHost")
	}
	if msg, failed := strings.CutPrefix(out, "fail:"); failed {
		fmt.Fprint(os.Stderr, msg)
		os.Exit(1)
	}
	fmt.Print(out)
	os.Exit(0)
}

// TestTransportFromEnv: stdio, the real binary, when unset; inproc only when
// asked for; anything else refused.
func TestTransportFromEnv(t *testing.T) {
	cases := []struct{ value, want, err string }{
		{"", TransportStdio, ""},
		{"stdio", TransportStdio, ""},
		{"http", TransportHTTP, ""},
		{"inproc", TransportInProc, ""},
		{"INPROC", "", `E2E_TRANSPORT="INPROC": want inproc, stdio or http`},
	}
	for _, c := range cases {
		t.Run(c.value, func(t *testing.T) {
			t.Setenv(TransportEnv, c.value)
			got, err := TransportFromEnv()
			if got != c.want || (err == nil) != (c.err == "") || (err != nil && err.Error() != c.err) {
				t.Fatalf("TransportFromEnv() = %q, %v; want %q, %q", got, err, c.want, c.err)
			}
		})
	}
}

func TestParseDockerInfo(t *testing.T) {
	h, err := ParseDockerInfo([]byte(`{"ServerVersion":"29.0.1","OperatingSystem":"Ubuntu 24.04 LTS","KernelVersion":"6.8.0-1017-azure",` +
		`"Architecture":"x86_64","CgroupVersion":"2","Name":"secret-host","ID":"abc"}`))
	if err != nil {
		t.Fatal(err)
	}
	if h.Docker != "29.0.1" || h.OS != "Ubuntu 24.04 LTS" || h.Kernel != "6.8" || h.Arch != "x86_64" || h.CgroupVersion != "2" {
		t.Fatalf("host = %+v", h)
	}
	for _, bad := range []struct{ raw, want string }{
		{`{`, "decode"},
		{`{"OperatingSystem":"x"}`, "no server version"},
	} {
		if _, err = ParseDockerInfo([]byte(bad.raw)); err == nil || !strings.Contains(err.Error(), bad.want) {
			t.Errorf("ParseDockerInfo(%s) = %v, want %q", bad.raw, err, bad.want)
		}
	}
}

func TestDockerHost(t *testing.T) {
	old := dockerCommand
	t.Cleanup(func() { dockerCommand = old })
	dockerCommand = []string{os.Args[0], "-test.run=^TestDockerHelperProcess$", "--"}

	t.Setenv(dockerHelperEnv, `{"ServerVersion":"28.5.0","CgroupVersion":"1"}`)
	h, err := DockerHost(context.Background())
	if err != nil || h.Docker != "28.5.0" || h.CgroupVersion != "1" {
		t.Fatalf("DockerHost() = %+v, %v", h, err)
	}

	t.Setenv(dockerHelperEnv, "fail:Cannot connect to the Docker daemon")
	if _, err = DockerHost(context.Background()); err == nil || !strings.Contains(err.Error(), "Cannot connect to the Docker daemon") {
		t.Fatalf("failing CLI: %v", err)
	}

	t.Setenv(dockerHelperEnv, "fail:")
	if _, err = DockerHost(context.Background()); err == nil || err.Error() != "docker info: exit status 1" {
		t.Fatalf("failing CLI without a message: %v", err)
	}

	dockerCommand = []string{"/nonexistent/arcane-mcp-e2e-docker"}
	if _, err = DockerHost(context.Background()); err == nil || !strings.HasPrefix(err.Error(), "docker info: ") {
		t.Fatalf("missing CLI: %v", err)
	}
}
