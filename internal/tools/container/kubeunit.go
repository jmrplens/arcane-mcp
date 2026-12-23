// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package container

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// Arcane sends stop and restart of a running container to the systemd unit
// its PODMAN_SYSTEMD_UNIT label names (container/service.go through
// ContainerUnitAction, Arcane v3.4.2 podman/service.go:170-215). The unit of
// a .kube quadlet, and Podman's podman-kube@ template, run a whole manifest,
// and their stop is podman kube down, so such a call asks first (D10).
const (
	// unitLabel is the label Podman gives every container a unit started,
	// from the variable of that name (types/podman.go QuadletUnit).
	unitLabel = "PODMAN_SYSTEMD_UNIT"
	// composeUnitPrefix starts the units of podman-compose, which Arcane
	// does not send container actions to (QuadletUnit).
	composeUnitPrefix = "podman-compose@"
	// kubeUnitPrefix starts the instances of the podman-kube@ template,
	// which label every container they play (podman-kube@.service.in:9).
	kubeUnitPrefix = "podman-kube@"
	// kubeQuadletType is the type of a .kube quadlet in Arcane's list.
	kubeQuadletType = "kube"
	// podmanNotDetected is Arcane's 400 on a host that is not Podman
	// (common/errors.go ErrPodmanNotDetected), where no unit runs
	// containers whatever their labels say.
	podmanNotDetected = "Podman was not detected"
)

// kubeUnitSays and kubeUnitNote are the served texts of the check. The note
// follows what was found, or that it could not be told.
const (
	kubeUnitSays = "the container belongs to a .kube quadlet or a podman-kube@ unit of a Podman host, or this server cannot tell"
	kubeUnitNote = "Such a unit is the whole manifest's: if the container is running, Arcane stops or restarts that unit, not this container alone, and podman kube down removes every pod of the manifest and deletes the Podman secrets named like its Secrets, or whose ID starts with such a name (for a .kube quadlet with KubeDownForce=true in [Kube], also the volumes named like its PersistentVolumeClaims and like the claims, ConfigMaps and Secrets its Pod documents mount, or the single volume whose name starts with such a name when no volume has that name). A restart then plays the manifest again."
)

// serviceContainerName is the name podman kube play gives the service
// container of a manifest: 12 digits of its SHA-256 and -service (Podman
// v5.8.0 abi/play.go:225-230). It is in no pod.
var serviceContainerName = regexp.MustCompile(`^[0-9a-f]{12}-service$`)

// containerDetails is the part of Arcane's container details the check
// reads. The rest, the environment with its secrets included, is not kept.
type containerDetails struct {
	Data struct {
		ID     string            `json:"id"`
		Name   string            `json:"name"`
		Labels map[string]string `json:"labels"`
	} `json:"data"`
}

// quadletList is the part of Arcane's quadlet list the check reads.
type quadletList struct {
	Success bool `json:"success"`
	Data    []struct {
		Name     string `json:"name"`
		Type     string `json:"type"`
		UnitName string `json:"unitName"`
	} `json:"data"`
}

// podList is the part of Arcane's pod list the check reads.
type podList struct {
	Success bool `json:"success"`
	Data    []struct {
		InfraID    string `json:"infraId"`
		Containers []struct {
			ID string `json:"id"`
		} `json:"containers"`
	} `json:"data"`
}

// kubeUnit is the ConfirmCheck of container.lifecycle: it reports a
// container that a .kube quadlet or a podman-kube@ unit runs. The label
// tells the second apart, but names the unit of a .kube quadlet as it names
// that of a .container one (web.service), so the quadlet list decides
// between them. A container without a unit label, as on a Docker host, costs
// one read and never asks. A failed read comes back with the finding, so
// that dispatch can fail the call with it when the stop would fail the same
// way (an Arcane it cannot reach, a credential refused, an environment
// offline or disabled) rather than ask about it.
func kubeUnit(ctx context.Context, deps *toolutil.Deps, spec *toolutil.ActionSpec, args map[string]any) (toolutil.Finding, error) {
	req, err := toolutil.BuildRequest(deps, spec, args)
	if err != nil {
		return toolutil.Finding{}, nil //nolint:nilerr // the call fails the same way in BuildRequest, with nothing sent, so this is no failed read
	}
	// The details have the path of the action, with GET.
	var c containerDetails
	if err = deps.Client.JSON(ctx, arcane.Request{Path: req.Path}, &c); err != nil {
		if arcane.StatusOf(err) == http.StatusNotFound {
			// Nothing to stop, and Arcane's own 404 says so, unless it says
			// that the environment is missing (then dispatch fails the call).
			return toolutil.Finding{}, err
		}
		return cannotTell(readFailed("the container", "containers:read", err)), err
	}
	if c.Data.ID == "" {
		return cannotTell("Arcane's answer about the container was incomplete"), nil
	}
	unit := c.Data.Labels[unitLabel]
	switch {
	case unit == "", strings.HasPrefix(unit, composeUnitPrefix):
		return toolutil.Finding{}, nil
	case strings.HasPrefix(unit, kubeUnitPrefix):
		return toolutil.Finding{Text: fmt.Sprintf("The container belongs to the systemd unit %s, of Podman's podman-kube@ template.", toolutil.QuoteValue(unit))}, nil
	}
	environment, _, _ := strings.Cut(req.Path, "/containers/")
	found, unknown, err := kubeQuadlet(ctx, deps, environment, unit)
	if unknown == "" {
		return found, nil
	}
	return playedContainer(ctx, deps, environment, c, unknown, err)
}

// kubeQuadlet looks unit up in the quadlet list, as Arcane does itself
// (podman/service.go quadletManaged). It returns the finding that names the
// .kube quadlet which makes the unit, an empty one for the unit of another
// quadlet or of none in the list, or why the list cannot tell, with the
// failed read when that is why.
func kubeQuadlet(ctx context.Context, deps *toolutil.Deps, environment, unit string) (found toolutil.Finding, unknown string, err error) {
	var list quadletList
	if err = deps.Client.JSON(ctx, everyRow(environment+"/podman/quadlets"), &list); err != nil {
		if notPodman(err) {
			return found, "", nil
		}
		return found, readFailed("the quadlet list", "podman-quadlets:list", err), err
	}
	if !list.Success {
		return found, "Arcane's quadlet list was incomplete", nil
	}
	template := unit
	if name, instance, instanced := strings.Cut(unit, "@"); instanced {
		template = name + "@" + path.Ext(instance)
	}
	for _, q := range list.Data {
		switch {
		case q.UnitName != unit && q.UnitName != template:
		case q.Type == kubeQuadletType:
			found.Text = fmt.Sprintf("The container belongs to the systemd unit %s of the quadlet %s.", toolutil.QuoteValue(unit), toolutil.QuoteValue(q.Name))
			return found, "", nil
		case q.Type == "":
			// Podman reports one file per unit and leaves the row of
			// another file of the same unit without a name or type
			// (v5.8.0 abi/quadlet.go:668-697).
			unknown = "a second quadlet file makes its systemd unit, and Arcane's list does not say of what type"
		}
	}
	return found, unknown, nil
}

// playedContainer decides without the quadlet list, which Podman before 5.8
// does not have and one template quadlet breaks on 5.8: podman kube play
// creates only pods and one service container, so a container that is in no
// pod and is not named like a service container is no manifest's. One in a
// pod may be a .kube quadlet's or a .pod quadlet's, and asks. unknown is why
// the quadlet list could not tell, and listErr its failed read, if that is
// why. The error returned is the last failed read the finding rests on: none
// once the pod list answered.
func playedContainer(ctx context.Context, deps *toolutil.Deps, environment string, c containerDetails, unknown string, listErr error) (toolutil.Finding, error) {
	if serviceContainerName.MatchString(strings.TrimPrefix(c.Data.Name, "/")) {
		return cannotTell(unknown, "the container is named like the service container of a manifest"), listErr
	}
	var pods podList
	if err := deps.Client.JSON(ctx, everyRow(environment+"/podman/pods"), &pods); err != nil {
		if notPodman(err) {
			return toolutil.Finding{}, nil
		}
		return cannotTell(unknown, readFailed("the pod list", "podman-pods:list", err)), err
	}
	if !pods.Success {
		return cannotTell(unknown, "Arcane's pod list was incomplete"), nil
	}
	for _, pod := range pods.Data {
		member := pod.InfraID == c.Data.ID
		for _, in := range pod.Containers {
			member = member || in.ID == c.Data.ID
		}
		if member {
			return cannotTell(unknown, "the container is in a pod, as those of a manifest are"), nil
		}
	}
	return toolutil.Finding{}, nil
}

// everyRow is the request of a whole Arcane list, which answers 20 rows
// unless limit says otherwise (-1 is all of them, pagination.go).
func everyRow(route string) arcane.Request {
	return arcane.Request{Path: route, Query: url.Values{"limit": {"-1"}}}
}

// cannotTell is the finding of a check that could not decide, for reasons.
func cannotTell(reasons ...string) toolutil.Finding {
	return toolutil.Finding{
		Text:   "This server could not tell whether the container belongs to a .kube quadlet or a podman-kube@ unit: " + strings.Join(reasons, ", and ") + ".",
		Unsure: true,
	}
}

// readFailed says which read failed and why, with the permission it needs
// when Arcane refused the credential's access (403: a 401 fails the call
// before any question, see toolutil.ConfirmCheck's Read).
func readFailed(what, permission string, err error) string {
	needs := ""
	if arcane.StatusOf(err) == http.StatusForbidden {
		needs = " (needs " + permission + ")"
	}
	return "reading " + what + needs + " failed (" + toolutil.ReadFailure(err) + ")"
}

// notPodman reports Arcane's answer that the environment is not Podman.
func notPodman(err error) bool {
	ae, ok := errors.AsType[*arcane.APIError](err)
	return ok && ae.Status == http.StatusBadRequest && strings.Contains(ae.Detail, podmanNotDetected)
}
