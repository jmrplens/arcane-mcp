// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"github.com/jmrplens/arcane-mcp/v3/cmd/audit_e2e_coverage/ledger"
)

// dockerCommand is the Docker CLI DockerHost runs, with any leading
// arguments (a variable for tests).
var dockerCommand = []string{"docker"}

// DockerHost asks the Docker daemon the docker CLI reaches (DOCKER_HOST, or
// the default socket: the one the estate's compose project runs on) to
// describe its host, for the run's provenance in the ledger. The estate's
// Docker-in-Docker daemons share that host's kernel, so its cgroup version is
// theirs.
func DockerHost(ctx context.Context) (*ledger.Host, error) {
	args := append(append([]string{}, dockerCommand[1:]...), "info", "--format", "{{json .}}")
	out, err := exec.CommandContext(ctx, dockerCommand[0], args...).Output() //nolint:gosec // G204: a fixed command and arguments
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && len(exit.Stderr) > 0 {
			return nil, fmt.Errorf("docker info: %w: %s", err, strings.TrimSpace(string(exit.Stderr)))
		}
		return nil, fmt.Errorf("docker info: %w", err)
	}
	return ParseDockerInfo(out)
}

// ParseDockerInfo reads the host description out of `docker info --format
// '{{json .}}'`. Only the fields ledger.Host names are kept, the kernel cut
// to its major and minor version: Docker's host name, IDs and paths are not. A daemon that reports no server version (the
// CLI's answer when the daemon is unreachable) is an error.
func ParseDockerInfo(raw []byte) (*ledger.Host, error) {
	var info struct {
		ServerVersion   string
		OperatingSystem string
		KernelVersion   string
		Architecture    string
		CgroupVersion   string
	}
	if err := json.Unmarshal(raw, &info); err != nil {
		return nil, fmt.Errorf("docker info: decode: %w", err)
	}
	if info.ServerVersion == "" {
		return nil, errors.New("docker info: the daemon reported no server version")
	}
	return &ledger.Host{
		OS: info.OperatingSystem, Kernel: ledger.KernelSeries(info.KernelVersion), Arch: info.Architecture,
		Docker: info.ServerVersion, CgroupVersion: info.CgroupVersion,
	}, nil
}
