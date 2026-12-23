// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"fmt"
	"hash/fnv"
	"maps"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Scenarios of the port domain on Arcane v3.2.1 (port.list): the row shape
// of published and exposed-only ports, search, sort and paging, stopped
// containers, the containers:list permission in the whole environment, Swarm
// ingress ports and Podman.

// portPrefix is the part every resource name of this domain's scenarios
// shares on one surface, mcpe2e-port-<run>-<surface>-: a search for it
// scopes port.list to them on the shared daemon.
func portPrefix(t *T) string { return fmt.Sprintf("mcpe2e-port-%s-%s-", runID, t.Surface[:3]) }

// portName is a resource name of this domain's scenarios.
func portName(t *T, label string) string { return portPrefix(t) + label }

// portHostPort is a host port for the Swarm scenario, unique to the run,
// surface and label, in 42000-49999.
func portHostPort(t *T, label string) int {
	h := fnv.New32a()
	_, _ = h.Write([]byte(runID + t.Surface + label))
	return 42000 + int(h.Sum32()%8000)
}

// portRows lists every row matching search, with extra arguments.
func portRows(t *T, search string, extra map[string]any) (rows []map[string]any, data map[string]any) {
	t.Helper()
	params := map[string]any{"search": search, "limit": -1}
	maps.Copy(params, extra)
	data = t.Must("port.list", params)
	return Items(data), data
}

// portRowKeys is the rows as containerName/containerPort/protocol, in order.
func portRowKeys(rows []map[string]any) []string {
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, Str(r, "containerName")+"/"+Str(r, "containerPort")+"/"+Str(r, "protocol"))
	}
	return out
}

// firstPublished is the first published row, or nil.
func firstPublished(rows []map[string]any) map[string]any {
	for _, r := range rows {
		if Str(r, "isPublished") == "true" {
			return r
		}
	}
	return nil
}

// portFixture is the two containers of TestPort_V3 on one surface.
type portFixture struct {
	prefix         string
	idA, nameA     string
	idB, nameB     string
	hostPort       string // A's published host port for 80/tcp
	keyAPub, keyAU string // row keys (portRowKeys) of A's two rows
	keyB           string
}

// TestPort_V3 drives port.list on the local environment: two running
// containers (A publishes 80/tcp on 0.0.0.0 and a random host port and exposes 9000/udp,
// B only exposes 7000/tcp) give three rows whose shape, search, sort and
// paging are checked, a third container publishes 80/tcp with no host IP
// (one row per binding: 0.0.0.0, and :: on a dual-stack daemon), a user
// granted containers:list on one container only is refused while a grant
// in the whole environment lists the rows, stopped containers have no rows
// (container.edit_config still shows the binding), and an environment list
// is refused by this server.
func TestPort_V3(t *testing.T) {
	EachSurface(t, func(t *T) {
		pullTestImage(t)
		fx := portStart(t)
		portShape(t, fx)
		portSearch(t, fx)
		portSort(t, fx)
		portPaging(t, fx)
		portUnspecifiedIP(t)
		portAccess(t, fx)
		portStopped(t, fx)

		msg := t.MustFail("port.list", map[string]any{"environmentId": t.EnvID() + "," + t.EnvID()}, false)
		if !strings.Contains(msg, "names one environment") {
			t.Fatalf("port.list with an environment list = %q", msg)
		}
	})
}

// portPublishV4 is the create arguments that publish 80/tcp on 0.0.0.0 and a
// random host port and expose 9000/udp. The binding names 0.0.0.0 because a
// binding without a host IP is published on 0.0.0.0 and on :: by a Docker
// daemon with IPv6, and Arcane lists one row per binding (distinct id and
// hostIp): the explicit address gives the three-row fixture exactly one
// published row on single-stack and dual-stack daemons alike.
// portUnspecifiedIP covers the binding without a host IP.
func portPublishV4() map[string]any {
	return map[string]any{
		"hostConfig": map[string]any{
			"portBindings": map[string]any{"80/tcp": []any{map[string]any{"hostIp": "0.0.0.0", "hostPort": ""}}},
		},
		"exposedPorts": map[string]any{"9000/udp": map[string]any{}},
	}
}

// portStart creates A and B and waits for their three rows.
func portStart(t *T) *portFixture {
	t.Helper()
	fx := &portFixture{prefix: portPrefix(t), nameA: portName(t, "a"), nameB: portName(t, "b")}
	fx.idA = portContainer(t, fx.nameA, testImage, portPublishV4())
	fx.idB = portContainer(t, fx.nameB, testImage, map[string]any{"exposedPorts": map[string]any{"7000": map[string]any{}}})
	fx.keyAPub, fx.keyAU, fx.keyB = fx.nameA+"/80/tcp", fx.nameA+"/9000/udp", fx.nameB+"/7000/tcp"
	t.Eventually(60*time.Second, "port.list to show the three rows of "+fx.prefix, func() bool {
		rows, _ := portRows(t, fx.prefix, nil)
		return len(rows) == 3
	})
	return fx
}

// portContainer creates and starts a long-running container of image with
// extra create arguments, deleted at the end of the scenario.
func portContainer(t *T, name, image string, extra map[string]any) string {
	t.Helper()
	params := map[string]any{
		"name":   name,
		"image":  image,
		"cmd":    []any{"sh", "-c", "trap 'exit 0' TERM; while true; do sleep 1; done"},
		"labels": map[string]any{"arcane-mcp-e2e": runID},
	}
	maps.Copy(params, extra)
	created := t.Must("container.create", params)
	id := Str(created, "id")
	if id == "" {
		t.Fatalf("container.create returned no id: %v", created)
	}
	t.Cleanup("container.delete", map[string]any{"containerId": id, "force": true, "volumes": true})
	coreWaitState(t, id, "running")
	return id
}

// portRowHas reports whether row is there and has every field of want.
func portRowHas(row map[string]any, want map[string]string) bool {
	if row == nil {
		return false
	}
	for k, v := range want {
		if Str(row, k) != v {
			return false
		}
	}
	return true
}

// portShape checks every field of the three rows and the counts.
func portShape(t *T, fx *portFixture) {
	t.Helper()
	rows, data := portRows(t, fx.prefix, nil)
	pub := FindItem(rows, "id", fx.idA+":0.0.0.0:"+Str(firstPublished(rows), "hostPort")+":80:tcp")
	if !portRowHas(pub, map[string]string{
		"containerId": fx.idA, "containerName": fx.nameA, "hostIp": "0.0.0.0", "containerPort": "80", "protocol": "tcp", "isPublished": "true",
	}) {
		t.Fatalf("A's published row is missing or wrong: %s", coreJSON(rows))
	}
	fx.hostPort = Str(pub, "hostPort")
	if n, err := strconv.Atoi(fx.hostPort); err != nil || n <= 0 {
		t.Fatalf("A's published row has hostPort %q", fx.hostPort)
	}
	udp := FindItem(rows, "id", fx.idA+"::0:9000:udp")
	if _, hasIP := udp["hostIp"]; hasIP || !portRowHas(udp, map[string]string{"hostPort": "0", "isPublished": "false", "containerName": fx.nameA}) {
		t.Fatalf("A's exposed 9000/udp row is missing or wrong: %s", coreJSON(rows))
	}
	b := FindItem(rows, "id", fx.idB+"::0:7000:tcp")
	if !portRowHas(b, map[string]string{"isPublished": "false", "containerPort": "7000", "containerName": fx.nameB}) {
		t.Fatalf("B's exposed 7000/tcp row is missing or wrong: %s", coreJSON(rows))
	}
	total, grand := coreNum(data, "pagination.totalItems"), coreNum(data, "pagination.grandTotalItems")
	if total != 3 || grand < total || coreNum(data, "pagination.totalPages") != 1 {
		t.Fatalf("port.list pagination for %s = %s", fx.prefix, coreJSON(data["pagination"]))
	}
}

// portSearch: by host port, by protocol (case-insensitively), and never by
// containerId.
func portSearch(t *T, fx *portFixture) {
	t.Helper()
	rows, _ := portRows(t, fx.hostPort, nil)
	if FindItem(rows, "id", fx.idA+":0.0.0.0:"+fx.hostPort+":80:tcp") == nil {
		t.Fatalf("search by host port %s misses A's row: %s", fx.hostPort, coreJSON(rows))
	}
	for _, r := range rows {
		if !strings.Contains(coreRaw(r), fx.hostPort) {
			t.Fatalf("search %s returned a row without it: %s", fx.hostPort, coreJSON(r))
		}
	}
	rows, _ = portRows(t, "UDP", nil)
	if FindItem(rows, "id", fx.idA+"::0:9000:udp") == nil || FindItem(rows, "id", fx.idB+"::0:7000:tcp") != nil {
		t.Fatalf("search UDP (case-insensitive) = %v", portRowKeys(rows))
	}
	rows, data := portRows(t, fx.idA, nil)
	for _, r := range rows {
		if Str(r, "containerId") == fx.idA {
			t.Fatalf("search by containerId matched A's row %s: containerId is not searched", coreJSON(r))
		}
	}
	if coreNum(data, "pagination.grandTotalItems") < 3 || coreNum(data, "pagination.totalItems") != float64(len(rows)) {
		t.Fatalf("pagination of a search by containerId = %s", coreJSON(data["pagination"]))
	}
}

// portSort: containerName desc and asc, the upper-case DESC that sorts
// ascending, isPublished, and hostPort (the default, also for an unknown
// field) putting unpublished rows last in both orders.
func portSort(t *T, fx *portFixture) {
	t.Helper()
	cases := []struct {
		sort, order string
		want        []string // the first rows, in order
	}{
		{"containerName", "desc", []string{fx.keyB, fx.keyAPub, fx.keyAU}},
		{"containerName", "asc", []string{fx.keyAPub, fx.keyAU, fx.keyB}},
		{"containerName", "DESC", []string{fx.keyAPub, fx.keyAU, fx.keyB}},
		{"isPublished", "", []string{fx.keyAPub, fx.keyAU, fx.keyB}},
		{"", "", []string{fx.keyAPub, fx.keyAU, fx.keyB}},
		{"no-such-field", "", []string{fx.keyAPub, fx.keyAU, fx.keyB}},
		{"hostPort", "desc", []string{fx.keyAPub}},
	}
	for _, c := range cases {
		extra := map[string]any{}
		if c.sort != "" {
			extra["sort"] = c.sort
		}
		if c.order != "" {
			extra["order"] = c.order
		}
		rows, _ := portRows(t, fx.prefix, extra)
		got := portRowKeys(rows)
		if len(got) != 3 || strings.Join(got[:len(c.want)], " ") != strings.Join(c.want, " ") {
			t.Fatalf("port.list sort=%q order=%q = %v, want %v first", c.sort, c.order, got, c.want)
		}
	}
}

// portPaging: a page of one, a page from an offset, every row with 0 and
// -1 (start ignored), a limit below -1 that counts as 20, and a start past
// the last row.
func portPaging(t *T, fx *portFixture) {
	t.Helper()
	one := t.Must("port.list", map[string]any{"search": fx.prefix, "sort": "containerName", "limit": 1})
	if got := portRowKeys(Items(one)); len(got) != 1 || got[0] != fx.keyAPub || Str(one, "pagination.hasNextPage") != "true" ||
		coreNum(one, "pagination.totalPages") != 3 {
		t.Fatalf("port.list limit 1 = %s", coreJSON(one))
	}
	second := t.Must("port.list", map[string]any{"search": fx.prefix, "sort": "containerName", "order": "desc", "start": 1, "limit": 2})
	if got := portRowKeys(Items(second)); strings.Join(got, " ") != fx.keyAPub+" "+fx.keyAU || Str(second, "pagination.hasNextPage") != "false" {
		t.Fatalf("port.list start 1 limit 2 = %s", coreJSON(second))
	}
	for _, limit := range []int{0, -1} {
		all := t.Must("port.list", map[string]any{"search": fx.prefix, "limit": limit, "start": 2})
		if len(Items(all)) != 3 || coreNum(all, "pagination.totalPages") != 1 {
			t.Fatalf("port.list limit %d (start ignored) = %s", limit, coreJSON(all))
		}
	}
	if neg := t.Must("port.list", map[string]any{"search": fx.prefix, "limit": -5}); coreNum(neg, "pagination.itemsPerPage") != 20 || len(Items(neg)) != 3 {
		t.Fatalf("port.list limit -5 = %s", coreJSON(neg))
	}
	if past := t.Must("port.list", map[string]any{"search": fx.prefix, "start": 10, "limit": 5}); len(Items(past)) != 0 || coreNum(past, "pagination.totalItems") != 3 {
		t.Fatalf("port.list start past the end = %s", coreJSON(past))
	}
}

// portUnspecifiedIP: a container C that publishes 80/tcp with the ports
// shorthand (no host IP, what most users send) has exactly one published
// row on 0.0.0.0 and, on a dual-stack daemon, one more on :: with the same
// host port, and no other row. C's name is outside the fixture's prefix, so
// the three-row checks never see it.
func portUnspecifiedIP(t *T) {
	t.Helper()
	name := strings.TrimSuffix(portPrefix(t), "-") + ".any"
	id := portContainer(t, name, testImage, map[string]any{"ports": map[string]any{"80": ""}})
	var rows []map[string]any
	t.Eventually(60*time.Second, "port.list to show the published row of "+name, func() bool {
		rows, _ = portRows(t, name, nil)
		return firstPublished(rows) != nil
	})
	portCheckUnspecified(t, rows, id, "80/tcp")
	for _, r := range rows {
		if Str(r, "isPublished") != "true" {
			t.Fatalf("C has an unpublished row: %s", coreJSON(rows))
		}
	}
	if len(rows) != 1 && len(rows) != 2 {
		t.Fatalf("C has %d rows, want 1 (0.0.0.0) or 2 (and ::): %s", len(rows), coreJSON(rows))
	}
}

// portCheckUnspecified checks the published rows of container id for port
// (containerPort/protocol), published with no host IP: exactly one on
// 0.0.0.0, and at most one more, which a dual-stack daemon adds, on :: with
// the same host port.
func portCheckUnspecified(t *T, rows []map[string]any, id, port string) {
	t.Helper()
	cport, proto, _ := strings.Cut(port, "/")
	var v4, v6 []map[string]any
	for _, r := range rows {
		if Str(r, "isPublished") != "true" || Str(r, "containerPort") != cport || Str(r, "protocol") != proto {
			continue
		}
		switch Str(r, "hostIp") {
		case "0.0.0.0":
			v4 = append(v4, r)
		case "::":
			v6 = append(v6, r)
		default:
			t.Fatalf("a published row of %s with no host IP has hostIp %q: %s", port, Str(r, "hostIp"), coreJSON(rows))
		}
	}
	if len(v4) != 1 || len(v6) > 1 {
		t.Fatalf("published rows of %s with no host IP: %d on 0.0.0.0 and %d on ::, want 1 and at most 1: %s", port, len(v4), len(v6), coreJSON(rows))
	}
	hostPort := Str(v4[0], "hostPort")
	if n, err := strconv.Atoi(hostPort); err != nil || n <= 0 ||
		!portRowHas(v4[0], map[string]string{"id": id + ":0.0.0.0:" + hostPort + ":" + cport + ":" + proto, "containerId": id}) {
		t.Fatalf("the 0.0.0.0 row of %s = %s", port, coreJSON(v4[0]))
	}
	if len(v6) == 0 {
		t.Logf("%s is published on 0.0.0.0 only", port)
		return
	}
	// The id joins containerId, hostIp (::), hostPort, ... with colons.
	if !portRowHas(v6[0], map[string]string{"id": id + ":" + "::" + ":" + hostPort + ":" + cport + ":" + proto, "containerId": id, "hostPort": hostPort}) {
		t.Fatalf("the :: row of %s does not match the 0.0.0.0 row (host port %s): %s", port, hostPort, coreJSON(v6[0]))
	}
}

// portAccess: a user whose role grants containers:list on container A only
// is refused (Arcane v3.2.1 checks the permission in the whole environment,
// port/handler.go:41), and lists the rows once the grant covers the
// environment.
func portAccess(t *T, fx *portFixture) {
	t.Helper()
	role := t.Must("role.create", map[string]any{"name": portName(t, "role"), "permissions": []any{"containers:list"}})
	roleID := Str(role, "id")
	if roleID == "" {
		t.Fatalf("role.create = %v", role)
	}
	t.Cleanup("role.delete", map[string]any{"id": roleID})
	u := identityNewUser(t, "port-user")
	as := identitySession(t, u)

	t.MustConfirm("role.user_assignments_set", map[string]any{"userId": u.ID, "assignments": []any{map[string]any{
		"roleId": roleID, "environmentId": t.EnvID(), "resourceType": "container", "resourceId": fx.idA,
	}}})
	if msg := as.MustFail("port.list", map[string]any{"search": fx.prefix}, false); !strings.Contains(msg, "containers:list") {
		t.Fatalf("port.list with a grant on one container = %q", msg)
	}

	t.MustConfirm("role.user_assignments_set", map[string]any{"userId": u.ID, "assignments": []any{map[string]any{
		"roleId": roleID, "environmentId": t.EnvID(),
	}}})
	t.Eventually(15*time.Second, "the environment-wide grant to list A and B's rows", func() bool {
		res := as.Attempt("port.list", map[string]any{"search": fx.prefix, "limit": -1}, false)
		return !res.IsError && len(Items(res.Data)) == 3
	})
	t.MustConfirm("role.user_assignments_set", map[string]any{"userId": u.ID, "assignments": []any{}})
}

// portStopped stops both containers: their rows go, and container.edit_config
// still shows A's configured binding (what the usage note points to).
func portStopped(t *T, fx *portFixture) {
	t.Helper()
	t.Must("container.lifecycle", map[string]any{"containerId": fx.idB, "action": "stop"})
	t.Eventually(60*time.Second, "B's rows to go once stopped", func() bool {
		rows, data := portRows(t, fx.nameB, nil)
		return len(rows) == 0 && coreNum(data, "pagination.totalItems") == 0
	})
	if rows, _ := portRows(t, fx.nameA, nil); len(rows) != 2 {
		t.Fatalf("A's rows after B stopped = %v", portRowKeys(rows))
	}
	t.Must("container.lifecycle", map[string]any{"containerId": fx.idA, "action": "stop"})
	t.Eventually(60*time.Second, "A's rows to go once stopped", func() bool {
		rows, _ := portRows(t, fx.prefix, nil)
		return len(rows) == 0
	})
	cfg := t.Must("container.edit_config", map[string]any{"containerId": fx.idA})
	if !strings.Contains(Str(cfg, "hostConfig.portBindings"), "80/tcp") {
		t.Fatalf("container.edit_config of stopped A has no 80/tcp binding: %s", coreJSON(cfg))
	}
}

// TestPort_V3Swarm: on the Swarm environment a service port published in
// ingress mode has no row, while a host-mode one has a row for the task
// container on the node Arcane talks to, which goes with the service. A
// dual-stack node publishes the host-mode port on 0.0.0.0 and on :: (two
// rows with the same host port), so the checks read every row, not a count.
func TestPort_V3Swarm(t *testing.T) {
	EachSurfaceWith(t, Options{Env: Swarm}, func(t *T) {
		swarmPull(t, "busybox", "1.37")
		name := portName(t, "svc")
		ingress, host := portHostPort(t, "ingress"), portHostPort(t, "host")
		if ingress == host {
			host++
		}
		created := t.Must("swarm_service.create", map[string]any{"spec": map[string]any{
			"Name":   name,
			"Labels": map[string]any{"arcane-mcp-e2e": runID},
			"TaskTemplate": map[string]any{
				"ContainerSpec": map[string]any{
					"Image":   swarmBusybox,
					"Command": []any{"sh", "-c", "trap 'exit 0' TERM; while true; do sleep 1; done"},
				},
			},
			"Mode": map[string]any{"Replicated": map[string]any{"Replicas": 1}},
			"EndpointSpec": map[string]any{"Ports": []any{
				map[string]any{"Protocol": "tcp", "TargetPort": 80, "PublishedPort": ingress, "PublishMode": "ingress"},
				map[string]any{"Protocol": "tcp", "TargetPort": 81, "PublishedPort": host, "PublishMode": "host"},
			}},
		}})
		svcID := Str(created, "id")
		if svcID == "" {
			t.Fatalf("swarm_service.create = %v", created)
		}
		t.Cleanup("swarm_service.delete", map[string]any{"serviceId": svcID})
		swarmWaitService(t, svcID, 1)

		var rows []map[string]any
		t.Eventually(60*time.Second, "the host-mode port of "+name, func() bool {
			rows, _ = portRows(t, name, nil)
			return firstPublished(rows) != nil
		})
		for _, r := range rows {
			if Str(r, "hostPort") == strconv.Itoa(ingress) || Str(r, "containerPort") == "80" {
				t.Fatalf("the ingress-mode port %d has a row: %s", ingress, coreJSON(rows))
			}
		}
		hostRow := firstPublished(rows)
		if Str(hostRow, "hostPort") != strconv.Itoa(host) || Str(hostRow, "containerPort") != "81" ||
			!strings.HasPrefix(Str(hostRow, "containerName"), name+".1.") {
			t.Fatalf("the host-mode row of %s = %s", name, coreJSON(rows))
		}
		if svc := t.Must("swarm_service.get", map[string]any{"serviceId": svcID}); !strings.Contains(coreRaw(svc), strconv.Itoa(ingress)) {
			t.Fatalf("swarm_service.get does not show the ingress port %d: %s", ingress, coreJSON(svc))
		}

		t.MustConfirm("swarm_service.delete", map[string]any{"serviceId": svcID})
		t.Eventually(60*time.Second, "the task container's row to go with the service", func() bool {
			left, _ := portRows(t, name, nil)
			return len(left) == 0
		})
	})
}

// TestPort_V3Podman: rows on the Podman environment have the shape of
// Docker's: 80/tcp published with no host IP is listed on 0.0.0.0 (Podman
// binds it there only, but a :: row with the same host port is accepted
// should a dual-stack Podman add one), and 9000/udp is exposed only.
func TestPort_V3Podman(t *testing.T) {
	EachSurfaceWith(t, Options{Env: Podman}, func(t *T) {
		if p := mustPull(t, map[string]any{"imageName": "docker.io/library/busybox", "tag": "1.37"}); Str(p, "status") != "completed" {
			t.Fatalf("image.pull on Podman = %v", p)
		}
		name := portName(t, "pod")
		id := portContainer(t, name, podmanBusybox, map[string]any{
			"ports": map[string]any{"80": ""}, "exposedPorts": map[string]any{"9000/udp": map[string]any{}},
		})
		var rows []map[string]any
		t.Eventually(60*time.Second, "port.list on Podman to show "+name, func() bool {
			rows, _ = portRows(t, name, nil)
			return firstPublished(rows) != nil && FindItem(rows, "id", id+"::0:9000:udp") != nil
		})
		portCheckUnspecified(t, rows, id, "80/tcp")
		published := 0
		for _, r := range rows {
			if Str(r, "isPublished") == "true" {
				published++
			}
		}
		if len(rows)-published != 1 {
			t.Fatalf("Podman rows of %s: want the exposed 9000/udp as the only unpublished one: %s", name, coreJSON(rows))
		}
	})
}
