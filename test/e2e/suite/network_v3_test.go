// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"fmt"
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"
)

// netName names a resource of the network scenarios with the network
// domain's prefix, unique to this run and surface.
func netName(t *T, label string) string {
	return fmt.Sprintf("mcpe2e-network-%s-%s-%s", runID, t.Surface[:3], label)
}

// netFixture is one surface's networks and containers.
type netFixture struct {
	prefix         string // common name prefix of this surface's networks
	tag            string // value of the mcpe2e-network label
	subnetA, prefA string // netA's subnet and the address prefix of its hosts (a.b.c.)
	idA, idB, idI  string // netA (subnet, labels tier=a), netB (name only), netI (internal, tier=b)
	nameA, nameB   string
	nameI          string
	run1, run2     string // running containers, run1 at .20 and run2 at .10 on netA
	stopped        string // stopped, on netA from its creation
	loose          string // stopped, on no network of ours
}

// netCreateSubnet creates a bridge network with a /24 of 10.160-219.x.0,
// retrying on a subnet another network of the shared daemon already uses.
func netCreateSubnet(t *T, name string, labels map[string]any) (id, subnet, prefix string) {
	t.Helper()
	for range 6 {
		b, c := 160+rand.IntN(60), rand.IntN(256)
		prefix = fmt.Sprintf("10.%d.%d.", b, c)
		subnet = prefix + "0/24"
		res := t.Attempt("network.create", map[string]any{
			"name": name,
			"options": map[string]any{
				"driver": "bridge", "attachable": true, "labels": labels,
				"ipam": map[string]any{"config": []any{map[string]any{"subnet": subnet, "gateway": prefix + "1"}}},
			},
		}, false)
		if !res.IsError {
			return Str(res.Data, "id"), subnet, prefix
		}
		if !strings.Contains(strings.ToLower(res.Text), "overlap") {
			t.Fatalf("network.create %s with subnet %s: %s", name, subnet, res.Text)
		}
		t.Logf("subnet %s taken on the shared daemon, trying another", subnet)
	}
	t.Fatalf("network.create %s: no free 10.x subnet after 6 tries", name)
	return "", "", ""
}

// netContainer creates a labeled busybox container (on networks when
// given), which Arcane starts, stops it unless start is set, and removes it
// in a Cleanup.
func netContainer(t *T, label string, networks []any, start bool) string {
	t.Helper()
	params := map[string]any{
		"name":   netName(t, label),
		"image":  testImage,
		"cmd":    []any{"sh", "-c", "trap 'exit 0' TERM; while true; do sleep 1; done"},
		"labels": map[string]any{"arcane-mcp-e2e": runID},
	}
	if networks != nil {
		params["networks"] = networks
	}
	id := Str(t.Must("container.create", params), "id")
	if id == "" {
		t.Fatalf("container.create %s returned no id", label)
	}
	t.Cleanup("container.delete", map[string]any{"containerId": id, "force": true, "volumes": true})
	if !start {
		// container.create starts the container: stop it.
		t.Must("container.lifecycle", map[string]any{"action": "stop", "containerId": id})
		coreWaitState(t, id, "exited")
	}
	return id
}

// netTestImage pulls the test image only when the daemon lacks it (the
// estate seeds it), so Docker Hub's pull rate limit cannot fail the
// scenario.
func netTestImage(t *T) {
	t.Helper()
	if res := t.Call("image.get", map[string]any{"imageId": testImage}, false); res.IsError {
		pullTestImage(t)
	}
}

// netEndpoints returns network.get's containersList as objects.
func netEndpoints(got map[string]any) []map[string]any {
	raw, _ := got["containersList"].([]any)
	out := make([]map[string]any, 0, len(raw))
	for _, r := range raw {
		if m, ok := r.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// netObjects reads data[key] as a list of objects.
func netObjects(data map[string]any, key string) []map[string]any {
	raw, _ := data[key].([]any)
	out := make([]map[string]any, 0, len(raw))
	for _, r := range raw {
		if m, ok := r.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// netWantFail runs a call that must fail and checks its text names want
// (case-insensitively).
func netWantFail(t *T, id string, params map[string]any, confirm bool, want ...string) {
	t.Helper()
	msg := t.MustFail(id, params, confirm)
	for _, w := range want {
		if !strings.Contains(strings.ToLower(msg), strings.ToLower(w)) {
			t.Fatalf("%s(%v) failed without %q: %s", id, params, w, msg)
		}
	}
}

// TestNetwork_V3 drives the network domain of Arcane v3.2.1 on every
// surface except network.prune (TestNetwork_V3Prune): creates with and
// without options and Arcane's refusals, the list's search, label, inUse
// and sort, the counts, inspect by ID, prefix and name with containersList
// sorted by address, the topology with running and paused containers,
// connect and disconnect (static address, aliases, stopped containers,
// confirm only for a disconnect) and delete with its refusals.
func TestNetwork_V3(t *testing.T) {
	EachSurface(t, func(t *T) {
		netTestImage(t)
		fx := netCreate(t)
		netAttach(t, fx)
		netInspect(t, fx)
		netTopology(t, fx)
		netList(t, fx)
		netDetach(t, fx)
		netDelete(t, fx)
	})
}

// netCreate creates the surface's three networks and checks create's
// refusals.
func netCreate(t *T) *netFixture {
	t.Helper()
	fx := &netFixture{prefix: netName(t, ""), tag: runID + "-" + t.Surface[:3]}
	fx.nameA, fx.nameB, fx.nameI = netName(t, "a"), netName(t, "b"), netName(t, "i")

	var created map[string]any
	fx.idA, fx.subnetA, fx.prefA = netCreateSubnet(t, fx.nameA, map[string]any{"mcpe2e-network": fx.tag, "tier": "a"})
	if fx.idA == "" {
		t.Fatalf("network.create %s returned no id", fx.nameA)
	}
	t.Cleanup("network.delete", map[string]any{"networkId": fx.idA})

	// name alone: options are optional in v3.2.1, Docker makes a bridge.
	created = t.Must("network.create", map[string]any{"name": fx.nameB})
	if fx.idB = Str(created, "id"); fx.idB == "" || Str(created, "activityId") == "" {
		t.Fatalf("network.create %s (name only) = %s", fx.nameB, coreJSON(created))
	}
	t.Cleanup("network.delete", map[string]any{"networkId": fx.idB})

	created = t.Must("network.create", map[string]any{"name": fx.nameI, "options": map[string]any{
		"internal": true, "checkDuplicate": true, "labels": map[string]any{"mcpe2e-network": fx.tag, "tier": "b"},
	}})
	if fx.idI = Str(created, "id"); fx.idI == "" {
		t.Fatalf("network.create %s returned no id: %s", fx.nameI, coreJSON(created))
	}
	t.Cleanup("network.delete", map[string]any{"networkId": fx.idI})

	b := t.Must("network.get", map[string]any{"networkId": fx.idB})
	if Str(b, "driver") != "bridge" || Str(b, "internal") != "false" || Str(b, "name") != fx.nameB {
		t.Fatalf("network.get %s (created with a name only) = %s", fx.nameB, coreJSON(b))
	}
	in := t.Must("network.get", map[string]any{"networkId": fx.idI})
	if Str(in, "internal") != "true" || Str(in, "labels.tier") != "b" {
		t.Fatalf("network.get %s (internal) = %s", fx.nameI, coreJSON(in))
	}
	a := t.Must("network.get", map[string]any{"networkId": fx.idA})
	if !strings.Contains(coreRaw(a["ipam"]), fx.subnetA) || !strings.Contains(coreRaw(a["ipam"]), fx.prefA+"1") || Str(a, "attachable") != "true" {
		t.Fatalf("network.get %s lacks subnet %s or gateway: %s", fx.nameA, fx.subnetA, coreJSON(a))
	}

	// Refusals: no name, a blank name, a taken name, a subnet that does not
	// parse, and neither IPv4 nor IPv6.
	netWantFail(t, "network.create", map[string]any{}, false, "name")
	netWantFail(t, "network.create", map[string]any{"name": "  "}, false, "name")
	netWantFail(t, "network.create", map[string]any{"name": fx.nameB}, false, "already exists")
	netWantFail(t, "network.create", map[string]any{"name": netName(t, "bad"), "options": map[string]any{
		"ipam": map[string]any{"config": []any{map[string]any{"subnet": "bad"}}},
	}}, false, "invalid")
	netWantFail(t, "network.create", map[string]any{"name": netName(t, "noip"), "options": map[string]any{"enableIPv4": false}}, false, "IPv4 or IPv6")
	// The name of a network Docker makes itself: Docker's own 403.
	netWantFail(t, "network.create", map[string]any{"name": "none"}, false, "403", "predefined none network", netDockerRefused)
	for _, n := range []string{"bad", "noip"} {
		t.MustFail("network.get", map[string]any{"networkId": netName(t, n)}, false)
	}
	return fx
}

// netAttach connects running and stopped containers, with static addresses
// and an alias, and checks connect's refusals. A connect needs no confirm.
func netAttach(t *T, fx *netFixture) {
	t.Helper()
	fx.run1 = netContainer(t, "run1", nil, true)
	fx.run2 = netContainer(t, "run2", nil, true)
	fx.stopped = netContainer(t, "stopped", []any{fx.nameA}, false)
	fx.loose = netContainer(t, "loose", nil, false)

	t.Must("network.container_attachment", map[string]any{
		"action": "connect", "networkId": fx.idA, "containerId": fx.run1, "ipv4Address": fx.prefA + "20", "aliases": []any{"net-alias"},
	})
	t.Must("network.container_attachment", map[string]any{
		"action": "connect", "networkId": fx.nameA, "containerId": netName(t, "run2"), "ipv4Address": fx.prefA + "10",
	})
	if got := t.Must("container.get", map[string]any{"containerId": fx.run1}); !strings.Contains(coreRaw(got), "net-alias") {
		t.Fatalf("container.get run1 has no alias net-alias: %s", coreJSON(got))
	}
	// A stopped container attaches too.
	t.Must("network.container_attachment", map[string]any{"action": "connect", "networkId": fx.idB, "containerId": fx.loose})
	if got := t.Must("container.get", map[string]any{"containerId": fx.loose}); !strings.Contains(coreRaw(got), fx.nameB) {
		t.Fatalf("container.get of the stopped container does not show %s: %s", fx.nameB, coreJSON(got))
	}

	// Refusals: a static address on a network without a user subnet, a
	// malformed address, and a container already connected (Docker's 403,
	// with a hint that does not blame the credential).
	netWantFail(t, "network.container_attachment", map[string]any{
		"action": "connect", "networkId": fx.idI, "containerId": fx.run1, "ipv4Address": "172.30.99.9",
	}, false, "user configured subnets")
	netWantFail(t, "network.container_attachment", map[string]any{
		"action": "connect", "networkId": fx.idA, "containerId": fx.run1, "ipv4Address": "1.2.3",
	}, false, "invalid")
	netWantFail(t, "network.container_attachment", map[string]any{
		"action": "connect", "networkId": fx.idA, "containerId": fx.run1,
	}, false, "403", "already exists", netDockerRefused)
}

// netDockerRefused is the hint of a 403 that is Docker's own.
const netDockerRefused = "Docker refused this"

// netInspect reads netA by ID, unique prefix and name, its containersList
// in both address orders, and an unknown network.
func netInspect(t *T, fx *netFixture) {
	t.Helper()
	for _, ref := range []string{fx.idA, fx.idA[:12], fx.nameA} {
		if got := t.Must("network.get", map[string]any{"networkId": ref}); Str(got, "id") != fx.idA {
			t.Fatalf("network.get %s = id %s, want %s", ref, Str(got, "id"), fx.idA)
		}
	}
	asc := netEndpoints(t.Must("network.get", map[string]any{"networkId": fx.idA, "sort": "ip"}))
	desc := netEndpoints(t.Must("network.get", map[string]any{"networkId": fx.idA, "sort": "ip", "order": "desc"}))
	if len(asc) != 2 || len(desc) != 2 {
		// Only the two running containers: the stopped one has no endpoint.
		t.Fatalf("network.get %s containersList = %v / %v, want run1 and run2 only", fx.nameA, asc, desc)
	}
	if Str(asc[0], "id") != fx.run2 || Str(asc[1], "id") != fx.run1 || Str(desc[0], "id") != fx.run1 || Str(desc[1], "id") != fx.run2 {
		t.Fatalf("containersList by ip: asc %v, desc %v (run1 %s at .20, run2 %s at .10)", asc, desc, fx.run1, fx.run2)
	}
	for _, e := range asc {
		want := fx.prefA + "10/24"
		if Str(e, "id") == fx.run1 {
			want = fx.prefA + "20/24"
		}
		if Str(e, "ipv4Address") != want || Str(e, "endpointId") == "" || Str(e, "macAddress") == "" || !strings.HasPrefix(Str(e, "name"), netName(t, "run")) {
			t.Fatalf("containersList entry %v, want ipv4Address %s, an endpointId, a macAddress and the name", e, want)
		}
	}
	t.MustFail("network.get", map[string]any{"networkId": netName(t, "missing")}, false)
}

// netTopology finds netA, the running containers and their edges, a paused
// container still there, and the stopped one absent. The graph is built on
// every call (v3.2.1), so a change shows at once.
func netTopology(t *T, fx *netFixture) {
	t.Helper()
	t.Must("container.lifecycle", map[string]any{"action": "pause", "containerId": fx.run2})
	defer t.Must("container.lifecycle", map[string]any{"action": "unpause", "containerId": fx.run2})

	topo := t.Must("network.topology", nil)
	nodes, edges := netObjects(topo, "nodes"), netObjects(topo, "edges")
	net := FindItem(nodes, "id", fx.idA)
	if net == nil || Str(net, "type") != "network" || Str(net, "metadata.driver") != "bridge" || Str(net, "name") != fx.nameA {
		t.Fatalf("network.topology node of %s = %v", fx.nameA, net)
	}
	if n := FindItem(nodes, "id", fx.run1); n == nil || Str(n, "type") != "container" || Str(n, "metadata.status") != "running" {
		t.Fatalf("network.topology node of run1 = %v", n)
	}
	if n := FindItem(nodes, "id", fx.run2); n == nil || Str(n, "metadata.status") != "paused" {
		t.Fatalf("network.topology node of the paused run2 = %v", n)
	}
	if FindItem(nodes, "id", fx.stopped) != nil {
		t.Fatalf("network.topology shows the stopped container %s", fx.stopped)
	}
	found := 0
	for _, e := range edges {
		if Str(e, "source") != fx.idA {
			continue
		}
		switch Str(e, "target") {
		case fx.run1:
			found++
			if Str(e, "ipv4Address") != fx.prefA+"20/24" {
				t.Fatalf("network.topology edge to run1 = %v", e)
			}
		case fx.run2:
			found++
		}
	}
	if found != 2 {
		t.Fatalf("network.topology has %d of the 2 edges from %s: %s", found, fx.nameA, coreJSON(edges))
	}
	// network.get lists the paused container too.
	if FindItem(netEndpoints(t.Must("network.get", map[string]any{"networkId": fx.idA})), "id", fx.run2) == nil {
		t.Fatalf("network.get %s does not list the paused run2", fx.nameA)
	}
}

// netList checks the list's search, label, inUse and sort filters and the
// counts. Totals are never compared exactly: other scenarios share the
// daemon.
func netList(t *T, fx *netFixture) {
	t.Helper()
	names := func(params map[string]any) []string {
		params["search"], params["limit"] = fx.prefix, 50
		var out []string
		for _, it := range Items(t.Must("network.list", params)) {
			out = append(out, Str(it, "name"))
		}
		return out
	}
	expect := func(what string, got []string, want ...string) {
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Fatalf("network.list %s = %v, want %v", what, got, want)
		}
	}
	expect("search", names(map[string]any{"sort": "name"}), fx.nameA, fx.nameB, fx.nameI)
	expect("sort created desc", names(map[string]any{"sort": "created", "order": "desc"}), fx.nameI, fx.nameB, fx.nameA)
	expect("label key", names(map[string]any{"label": "mcpe2e-network", "sort": "name"}), fx.nameA, fx.nameI)
	expect("label tier=a", names(map[string]any{"label": "tier=a"}), fx.nameA)
	expect("label tier=c", names(map[string]any{"label": "tier=c"}))
	// netB holds the stopped container "loose", netA running ones: in use.
	expect("inUse true", names(map[string]any{"inUse": "true", "sort": "name"}), fx.nameA, fx.nameB)
	expect("inUse false", names(map[string]any{"inUse": "false"}), fx.nameI)
	item := FindItem(Items(t.Must("network.list", map[string]any{"search": fx.nameA})), "name", fx.nameA)
	if item == nil || Str(item, "id") != fx.idA || Str(item, "inUse") != "true" || Str(item, "isDefault") != "false" || Str(item, "labels.tier") != "a" {
		t.Fatalf("network.list item of %s = %v", fx.nameA, item)
	}

	counts := t.Must("network.counts", nil)
	total, inuse, unused := coreNum(counts, "total"), coreNum(counts, "inuse"), coreNum(counts, "unused")
	if total < 6 || inuse < 5 || unused < 1 || inuse+unused != total {
		// bridge, host, none, netA and netB in use, netI unused at least.
		t.Fatalf("network.counts = %v", counts)
	}
}

// netDetach disconnects a running and a stopped container (confirm needed,
// refused without it with the ConfirmNote) and checks disconnect's refusals.
func netDetach(t *T, fx *netFixture) {
	t.Helper()
	params := map[string]any{"action": "disconnect", "networkId": fx.idA, "containerId": fx.run1}
	netWantFail(t, "network.container_attachment", params, false, "destructive when", "drops the container's endpoint")
	t.MustConfirm("network.container_attachment", params)
	ends := netEndpoints(t.Must("network.get", map[string]any{"networkId": fx.idA}))
	if FindItem(ends, "id", fx.run1) != nil || FindItem(ends, "id", fx.run2) == nil {
		t.Fatalf("network.get %s after run1's disconnect = %v", fx.nameA, ends)
	}
	if got := t.Must("container.get", map[string]any{"containerId": fx.run1}); strings.Contains(coreRaw(got), "net-alias") {
		t.Fatalf("container.get run1 still has its alias after the disconnect: %s", coreJSON(got))
	}
	// The second disconnect is refused.
	netWantFail(t, "network.container_attachment", params, true, "500", "not connected")
	// A stale endpoint of a container that never existed: 404.
	netWantFail(t, "network.container_attachment", map[string]any{
		"action": "disconnect", "networkId": fx.idA, "containerId": netName(t, "ghost"), "force": true,
	}, true, "not found")

	// The stopped container leaves netB.
	t.MustConfirm("network.container_attachment", map[string]any{"action": "disconnect", "networkId": fx.nameB, "containerId": fx.loose})
	if got := t.Must("container.get", map[string]any{"containerId": fx.loose}); strings.Contains(coreRaw(got), fx.nameB) {
		t.Fatalf("container.get of the stopped container still shows %s: %s", fx.nameB, coreJSON(got))
	}
}

// netDelete checks delete's confirm and refusals, then removes the networks
// by name, ID prefix and ID: netA once only its stopped container
// references it, which then fails to start.
func netDelete(t *T, fx *netFixture) {
	t.Helper()
	netWantFail(t, "network.delete", map[string]any{"networkId": fx.idA}, false, "fail to start")
	// run2 still runs on netA, and Docker keeps its predefined networks:
	// Docker's 403 for both.
	netWantFail(t, "network.delete", map[string]any{"networkId": fx.idA}, true, "403", "active endpoints", netDockerRefused)
	netWantFail(t, "network.delete", map[string]any{"networkId": "none"}, true, "403", "pre-defined network", netDockerRefused)
	netWantFail(t, "network.delete", map[string]any{"networkId": netName(t, "missing")}, true, "not found")

	t.MustConfirm("network.delete", map[string]any{"networkId": fx.nameI})
	t.MustConfirm("network.delete", map[string]any{"networkId": fx.idB[:12]})
	t.Must("container.lifecycle", map[string]any{"action": "stop", "containerId": fx.run2})
	coreWaitState(t, fx.run2, "exited")
	t.MustConfirm("network.delete", map[string]any{"networkId": fx.idA})
	for _, id := range []string{fx.idA, fx.idB, fx.idI} {
		t.MustFail("network.get", map[string]any{"networkId": id}, false)
	}
	if left := Items(t.Must("network.list", map[string]any{"search": fx.prefix})); len(left) != 0 {
		t.Fatalf("network.list still shows %v", left)
	}
	// The container created on netA cannot start without it.
	netWantFail(t, "container.lifecycle", map[string]any{"action": "start", "containerId": fx.stopped}, false, "not found")
}

// netPruneAgent runs a Docker daemon of its own inside the estate's Swarm
// daemon, enrolls an agent for it (pv3Agent, on the Swarm daemon's network
// namespace, which reaches manager a by its compose name) and returns the
// agent's environment ID, or "" when a pull was excused (pv3Pull). A prune
// there removes nothing another scenario uses. Everything goes when t ends.
func netPruneAgent(t *testing.T) string {
	t.Helper()
	h := newT(t, "dynamic", Options{Env: Swarm})
	image, ok := scenarioDind(t, h)
	if !ok {
		return ""
	}
	port := hostPorts.Take(1)
	created := h.Call("container.create", map[string]any{
		"name":       fmt.Sprintf("mcpe2e-network-%s-pruned", runID),
		"image":      image,
		"privileged": true,
		"env":        []any{"DOCKER_TLS_CERTDIR="},
		"cmd": []any{
			"--host=unix:///var/run/docker.sock", "--host=tcp://0.0.0.0:2375", "--tls=false",
			"--bip=10.235.0.1/24", "--default-address-pool", "base=10.236.0.0/16,size=24",
		},
		"ports":  map[string]any{"2375": strconv.Itoa(port)},
		"labels": map[string]any{"arcane-mcp-e2e": runID},
	}, false)
	id := Str(created.Data, "id")
	if created.IsError || id == "" {
		t.Fatalf("container.create (prune daemon): %s", created.Text)
	}
	h.Cleanup("container.delete", map[string]any{"containerId": id, "force": true, "volumes": true})
	swarmWaitDind(h, id)
	return pv3Agent(t, h, "network-prune", fmt.Sprintf("tcp://127.0.0.1:%d", port))
}

// TestNetwork_V3Prune prunes the networks of a Docker daemon of its own
// (netPruneAgent), never the shared one, on every surface: the refusal
// without confirm with its ConfirmNote, then the unused networks gone and
// only Docker's defaults left, counted exactly since nothing else runs
// there.
func TestNetwork_V3Prune(t *testing.T) {
	env := netPruneAgent(t)
	if env == "" {
		return
	}
	EachSurface(t, func(t *T) {
		var made []string
		for _, l := range []string{"p1", "p2"} {
			name := netName(t, l)
			created := t.Must("network.create", map[string]any{"environmentId": env, "name": name, "options": map[string]any{"driver": "bridge"}})
			if Str(created, "id") == "" {
				t.Fatalf("network.create %s on the prune daemon = %s", name, coreJSON(created))
			}
			made = append(made, name)
		}
		before := t.Must("network.counts", map[string]any{"environmentId": env})
		if coreNum(before, "unused") != 2 || coreNum(before, "total") != 5 || coreNum(before, "inuse") != 3 {
			t.Fatalf("network.counts on the prune daemon = %v, want 2 unused of 5", before)
		}
		netWantFail(t, "network.prune", map[string]any{"environmentId": env}, false, "only stopped containers use")

		pruned := t.MustConfirm("network.prune", map[string]any{"environmentId": env})
		deleted := coreRaw(pruned["networksDeleted"])
		for _, name := range made {
			if !strings.Contains(deleted, name) {
				t.Fatalf("network.prune networksDeleted lacks %s: %s", name, coreJSON(pruned))
			}
			t.MustFail("network.get", map[string]any{"environmentId": env, "networkId": name}, false)
		}
		if Str(pruned, "activityId") == "" {
			t.Fatalf("network.prune answered no activityId: %s", coreJSON(pruned))
		}
		after := t.Must("network.counts", map[string]any{"environmentId": env})
		if coreNum(after, "unused") != 0 || coreNum(after, "total") != 3 {
			t.Fatalf("network.counts after the prune = %v, want bridge, host and none only", after)
		}
		for _, it := range Items(t.Must("network.list", map[string]any{"environmentId": env})) {
			if Str(it, "isDefault") != "true" {
				t.Fatalf("network.list after the prune still shows %v", it)
			}
		}
	})
}
